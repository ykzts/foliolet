package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ykzts/foliolet/internal/store"
)

type deliveryReport struct {
	EventID string           `json:"eventId"`
	Topic   string           `json:"topic"`
	Outcome string           `json:"outcome"`
	Targets []store.Delivery `json:"deliveries"`
}

func (api *controls) deliveries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("event")
	sequence, found := api.db.ParseEventID(id)
	if !found {
		http.NotFound(w, r)
		return
	}
	wait := 0
	if r.URL.Query().Has("wait_ms") {
		var err error
		wait, err = strconv.Atoi(r.URL.Query().Get("wait_ms"))
		if err != nil || wait < 0 || wait > 5000 {
			http.Error(w, "wait_ms must be an integer between 0 and 5000.", http.StatusBadRequest)
			return
		}
	}

	report, err := api.report(r.Context(), id, sequence)
	if err != nil {
		writeLookupError(w, r, err)
		return
	}
	if wait == 0 || report.Outcome != "pending" {
		writeReport(w, http.StatusOK, report)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(wait)*time.Millisecond)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if r.Context().Err() == nil {
				report.Outcome = "timeout"
				writeReport(w, http.StatusRequestTimeout, report)
			}
			return
		case <-ticker.C:
			current, err := api.report(ctx, id, sequence)
			if ctx.Err() != nil {
				continue
			}
			if err != nil {
				writeLookupError(w, r, err)
				return
			}
			report = current
			if report.Outcome != "pending" {
				writeReport(w, http.StatusOK, report)
				return
			}
		}
	}
}

func (api *controls) report(ctx context.Context, id string, sequence int64) (deliveryReport, error) {
	topic, attempts, err := api.db.Deliveries(ctx, sequence)
	if err != nil {
		return deliveryReport{}, err
	}
	subscriptions := api.webhooks.Subscribers(topic)
	report := deliveryReport{
		EventID: id, Topic: topic, Outcome: "success", Targets: make([]store.Delivery, 0, len(subscriptions)),
	}
	completed := make(map[string]store.Delivery, len(attempts))
	for _, attempt := range attempts {
		completed[attempt.Subscription] = attempt
	}
	for _, name := range subscriptions {
		attempt, found := completed[name]
		if !found {
			attempt = store.Delivery{Subscription: name, Outcome: "pending"}
			report.Outcome = "pending"
		} else if attempt.Outcome == "failed" && report.Outcome != "pending" {
			report.Outcome = "failed"
		}
		report.Targets = append(report.Targets, attempt)
	}
	return report, nil
}

func writeLookupError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "Could not inspect webhook deliveries.", http.StatusInternalServerError)
}

func writeReport(w http.ResponseWriter, status int, report deliveryReport) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(report)
}
