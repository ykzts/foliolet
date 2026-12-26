package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/ykzts/foliolet/internal/control"
)

// healthcheckAddrEnv sets the address where command-line options are not
// available. `docker run --health-cmd` needs a shell, which the image lacks.
const healthcheckAddrEnv = "FOLIOLET_HEALTHCHECK_ADDR"

// healthcheck returns an error unless the instance at the address is ready.
func healthcheck(ctx context.Context, args []string, stdout io.Writer) error {
	address := os.Getenv(healthcheckAddrEnv)
	if address == "" {
		address = defaultAddr
	}
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", address, "address of the instance")
	timeout := flags.Duration("timeout", 3*time.Second, "time limit of the check")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(stdout, usage)
			return err
		}
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), usage)
	}
	if *addr == "" {
		return fmt.Errorf("--addr must have a nonempty value\n%s", usage)
	}
	if *timeout <= 0 {
		return fmt.Errorf("--timeout must be positive\n%s", usage)
	}

	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost"+control.ReadyzPath, nil)
	if err != nil {
		return err
	}
	// Dialing the address directly ignores proxy settings and accepts the same
	// values as the listen address, such as 0.0.0.0:8080 and :8080.
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, *addr)
		},
		DisableKeepAlives: true,
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		return fmt.Errorf("check readiness at %q: %w", *addr, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("check readiness at %q: HTTP %d", *addr, response.StatusCode)
	}
	return nil
}
