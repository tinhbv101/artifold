// Command loadtest simulates members using a running server at once and reports latency, delivery delay and errors.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"
)

type account struct {
	ID      int64  `json:"id"`
	Session string `json:"session"`
	Email   string `json:"-"`
}

type options struct {
	app, debug, accounts, data, scenario, out string
	users                                     int
	length, ramp                              time.Duration
	prepare, allowRemote                      bool
}

func main() {
	var o options
	flag.StringVar(&o.app, "app", "http://localhost:18640", "app origin of the server")
	flag.StringVar(&o.debug, "debug", "", "origin of the server's TP_DEBUG_ADDR, for memory, goroutines and CPU")
	flag.StringVar(&o.accounts, "accounts", "accounts.json", "test sessions printed by e2e/seed users")
	flag.StringVar(&o.data, "data", "dataset.json", "ids of the test pages, written by -prepare")
	flag.StringVar(&o.scenario, "scenario", "mix", "one of "+strings.Join(scenarioNames(), ", "))
	flag.StringVar(&o.out, "out", "", "append the result as one JSON line to this file")
	flag.IntVar(&o.users, "users", 25, "members at the same time")
	flag.DurationVar(&o.length, "for", time.Minute, "measured time")
	flag.DurationVar(&o.ramp, "ramp", 5*time.Second, "time over which members join, not measured except for joining")
	flag.BoolVar(&o.prepare, "prepare", false, "create the test pages instead of running a scenario")
	flag.BoolVar(&o.allowRemote, "allow-remote", false, "allow a server that is not on a loopback address")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, o); err != nil {
		log.Fatalf("loadtest: %v", err)
	}
}

func run(ctx context.Context, o options) error {
	accounts, err := readAccounts(o.accounts)
	if err != nil {
		return err
	}
	s := newSite(o.app, o.allowRemote)
	if err := s.reachable(ctx); err != nil {
		return err
	}
	if o.prepare {
		d, err := prepare(ctx, s, accounts)
		if err != nil {
			return err
		}
		return writeJSON(o.data, d)
	}
	var d dataset
	if err := readJSON(o.data, &d); err != nil {
		return err
	}
	pick, ok := scenarios[o.scenario]
	if !ok {
		return fmt.Errorf("unknown scenario %q", o.scenario)
	}
	if o.users < 1 || o.users > len(accounts) {
		return fmt.Errorf("-users must be 1 to %d, the number of accounts", len(accounts))
	}
	rec := newRecorder()
	probe := watchServer(ctx, s, o.debug)
	simulate(ctx, s, rec, d, accounts[:o.users], pick, o)
	res := rec.result(o.scenario, o.users, o.length)
	if res.Server, err = probe(); err != nil {
		return err
	}
	res.print(os.Stdout)
	if o.out == "" {
		return nil
	}
	f, err := os.OpenFile(o.out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(res), f.Close())
}

func readAccounts(path string) ([]account, error) {
	var byEmail map[string]account
	if err := readJSON(path, &byEmail); err != nil {
		return nil, err
	}
	out := make([]account, 0, len(byEmail))
	for email, a := range byEmail {
		a.Email = email
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b account) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
