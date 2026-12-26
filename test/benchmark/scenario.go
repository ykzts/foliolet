package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const (
	managementMedia = "application/vnd.contentful.management.v1+json"
	webhookTimeout  = 30 * time.Second
	apiRoot         = "/spaces/" + space + "/environments/" + environment
)

type settings struct {
	starts  int           // process starts and resets for each worker
	samples int           // timed requests of each kind for each worker
	warmup  int           // untimed requests before each kind of request
	settle  time.Duration // pause between readiness and the idle measurement
}

type measurement struct {
	data    dataset
	workers int

	readiness, idRead, page, linked, publish, dispatch, reset []time.Duration

	// Memory is the sum for all workers.
	idle, startupPeak, peak int64
}

type worker struct {
	id       int
	receiver *receiver
	webhooks string
	process  *instance
	marker   string // title of the last publication
	entry    string // ID of the last publication
}

func (w *worker) stop() {
	if w.process != nil {
		w.process.stop()
		w.process = nil
	}
}

// measure runs every phase on all workers at the same time. A phase starts
// after all workers have finished the previous one.
func measure(ctx context.Context, binary, workdir string, data dataset, count int, options settings) (measurement, error) {
	result := measurement{data: data, workers: count}
	var workers []*worker
	defer func() {
		for _, w := range workers {
			w.stop()
			w.receiver.close()
		}
	}()
	for id := range count {
		target, err := listen()
		if err != nil {
			return result, err
		}
		w := &worker{id: id, receiver: target, webhooks: filepath.Join(workdir, fmt.Sprintf("webhooks-%d.json", id))}
		workers = append(workers, w)
		if err := target.configure(w.webhooks); err != nil {
			return result, err
		}
	}

	for range options.starts {
		for _, w := range workers {
			w.stop()
		}
		samples, err := together(workers, func(w *worker) ([]time.Duration, error) {
			process, elapsed, err := launch(ctx, binary, data.dir, w.webhooks)
			w.process = process
			return []time.Duration{elapsed}, err
		})
		if err != nil {
			return result, err
		}
		result.readiness = append(result.readiness, samples...)
	}

	select {
	case <-time.After(options.settle):
	case <-ctx.Done():
		return result, ctx.Err()
	}
	for _, w := range workers {
		usage, err := w.process.memory()
		if err != nil {
			return result, err
		}
		result.idle += usage.resident
		result.startupPeak += usage.peak
	}

	for _, phase := range []struct {
		samples *[]time.Duration
		read    func(dataset, int) (string, func([]byte) error)
	}{
		{&result.idRead, readID}, {&result.page, readPage}, {&result.linked, readLinked},
	} {
		samples, err := together(workers, func(w *worker) ([]time.Duration, error) {
			return repeat(options, func(i int) (time.Duration, error) {
				path, check := phase.read(data, i)
				reply, err := w.process.send(ctx, "GET", path, nil, nil)
				if err != nil {
					return 0, err
				}
				if err := check(reply.body); err != nil {
					return 0, fmt.Errorf("GET %s: %w", path, err)
				}
				return reply.elapsed, nil
			})
		})
		if err != nil {
			return result, err
		}
		*phase.samples = samples
	}

	var mu sync.Mutex
	var err error
	result.publish, err = together(workers, func(w *worker) ([]time.Duration, error) {
		dispatch := make([]time.Duration, 0, options.samples)
		publish, err := repeat(options, func(i int) (time.Duration, error) {
			committed, arrived, err := w.publish(ctx, data, i)
			if i >= options.warmup {
				dispatch = append(dispatch, arrived)
			}
			return committed, err
		})
		mu.Lock()
		defer mu.Unlock()
		result.dispatch = append(result.dispatch, dispatch...)
		return publish, err
	})
	if err != nil {
		return result, err
	}
	// The workers published the same entries, so a shared database would hold
	// the title of another worker.
	if err := verify(ctx, workers, true); err != nil {
		return result, err
	}

	result.reset, err = together(workers, func(w *worker) ([]time.Duration, error) {
		samples := make([]time.Duration, 0, options.starts)
		for range options.starts {
			reply, err := w.process.send(ctx, "POST", "/__foliolet/reset", map[string]string{"X-Foliolet-Control": "reset"}, nil)
			if err != nil {
				return nil, err
			}
			samples = append(samples, reply.elapsed)
		}
		return samples, nil
	})
	if err != nil {
		return result, err
	}
	if err := verify(ctx, workers, false); err != nil {
		return result, err
	}
	for _, w := range workers {
		usage, err := w.process.memory()
		if err != nil {
			return result, err
		}
		result.peak += usage.peak
	}
	return result, nil
}

// together runs work for all workers concurrently and combines their samples.
func together(workers []*worker, work func(*worker) ([]time.Duration, error)) ([]time.Duration, error) {
	samples := make([][]time.Duration, len(workers))
	failures := make([]error, len(workers))
	var group sync.WaitGroup
	for i, w := range workers {
		group.Go(func() {
			samples[i], failures[i] = work(w)
			if failures[i] != nil {
				failures[i] = fmt.Errorf("worker %d: %w", w.id, failures[i])
			}
		})
	}
	group.Wait()
	var combined []time.Duration
	for _, values := range samples {
		combined = append(combined, values...)
	}
	return combined, errors.Join(failures...)
}

func repeat(options settings, work func(int) (time.Duration, error)) ([]time.Duration, error) {
	samples := make([]time.Duration, 0, options.samples)
	for i := range options.warmup + options.samples {
		elapsed, err := work(i)
		if err != nil {
			return nil, err
		}
		if i >= options.warmup {
			samples = append(samples, elapsed)
		}
	}
	return samples, nil
}

// target spreads consecutive requests over the published articles.
func target(data dataset, i int) string {
	return data.published[i*37%len(data.published)]
}

func readID(data dataset, i int) (string, func([]byte) error) {
	id := target(data, i)
	return apiRoot + "/entries/" + id, func(body []byte) error {
		var item struct {
			Sys struct{ ID string }
		}
		if err := json.Unmarshal(body, &item); err != nil {
			return err
		}
		if item.Sys.ID != id {
			return fmt.Errorf("got entry %q", item.Sys.ID)
		}
		return nil
	}
}

type collection struct {
	Total    int
	Items    []json.RawMessage
	Includes struct{ Entry, Asset []json.RawMessage }
}

const pageSize = 20

func readPage(data dataset, i int) (string, func([]byte) error) {
	selected := i % categories
	query := url.Values{
		"content_type": {"article"}, "fields.category": {category(selected)}, "locale": {otherLocale},
		"order": {"-fields.publishedOn"}, "limit": {strconv.Itoa(pageSize)}, "include": {"0"},
	}
	return apiRoot + "/entries?" + query.Encode(), func(body []byte) error {
		var page collection
		if err := json.Unmarshal(body, &page); err != nil {
			return err
		}
		if want := data.matches[selected]; page.Total != want || len(page.Items) != min(want, pageSize) {
			return fmt.Errorf("got %d of %d entries, want a total of %d", len(page.Items), page.Total, want)
		}
		return nil
	}
}

func readLinked(data dataset, i int) (string, func([]byte) error) {
	query := url.Values{"sys.id": {target(data, i)}, "include": {"2"}}
	return apiRoot + "/entries?" + query.Encode(), func(body []byte) error {
		var page collection
		if err := json.Unmarshal(body, &page); err != nil {
			return err
		}
		if len(page.Items) != 1 || len(page.Includes.Entry) == 0 || len(page.Includes.Asset) == 0 {
			return fmt.Errorf("got %d entries with %d linked entries and %d linked assets",
				len(page.Items), len(page.Includes.Entry), len(page.Includes.Asset))
		}
		return nil
	}
}

// publish edits an entry and measures its publication. The first duration ends
// with the response, which follows the commit of the entry and its event. The
// second ends when the webhook request reaches the receiver. The receiver waits
// for the publish response before it answers.
func (w *worker) publish(ctx context.Context, data dataset, i int) (committed, arrived time.Duration, err error) {
	w.entry = target(data, i)
	w.marker = fmt.Sprintf("Worker %d publication %d", w.id, i)
	path := apiRoot + "/entries/" + w.entry
	header := map[string]string{"Accept": managementMedia, "Content-Type": managementMedia}

	reply, err := w.process.send(ctx, "GET", path, header, nil)
	if err != nil {
		return 0, 0, err
	}
	var entry struct {
		Sys    struct{ Version int }
		Fields map[string]map[string]any
	}
	if err := json.Unmarshal(reply.body, &entry); err != nil {
		return 0, 0, err
	}
	entry.Fields["title"][defaultLocale] = w.marker
	draft, err := json.Marshal(map[string]any{"fields": entry.Fields})
	if err != nil {
		return 0, 0, err
	}
	header["X-Contentful-Version"] = strconv.Itoa(entry.Sys.Version)
	if _, err := w.process.send(ctx, "PUT", path, header, draft); err != nil {
		return 0, 0, err
	}

	header["X-Contentful-Version"] = strconv.Itoa(entry.Sys.Version + 1)
	started := time.Now()
	reply, err = w.process.send(ctx, "PUT", path+"/published", header, nil)
	if err != nil {
		return 0, 0, err
	}
	select {
	case event := <-w.receiver.arrivals:
		close(event.release)
		if !bytes.Contains(event.payload, []byte(w.marker)) {
			return 0, 0, errors.New("the receiver got an event of another publication")
		}
		arrived = event.at.Sub(started)
	case <-time.After(webhookTimeout):
		return 0, 0, errors.New("the receiver got no event")
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	}

	// Finish the delivery so that it does not overlap with the next sample.
	outcome, err := w.process.send(ctx, "GET", "/__foliolet/deliveries/"+reply.header.Get("X-Foliolet-Event")+"?wait_ms=5000", nil, nil)
	if err != nil {
		return 0, 0, err
	}
	var report struct{ Outcome string }
	if err := json.Unmarshal(outcome.body, &report); err != nil {
		return 0, 0, err
	}
	if report.Outcome != "success" {
		return 0, 0, fmt.Errorf("webhook delivery: %s", report.Outcome)
	}
	return reply.elapsed, arrived, nil
}

// verify reads the last publication of every worker through Delivery. Its title
// is present before a reset and absent afterwards.
func verify(ctx context.Context, workers []*worker, present bool) error {
	_, err := together(workers, func(w *worker) ([]time.Duration, error) {
		reply, err := w.process.send(ctx, "GET", apiRoot+"/entries/"+w.entry, nil, nil)
		if err != nil {
			return nil, err
		}
		if bytes.Contains(reply.body, []byte(w.marker)) != present {
			return nil, fmt.Errorf("entry %q does not have the expected state", w.entry)
		}
		return nil, nil
	})
	return err
}
