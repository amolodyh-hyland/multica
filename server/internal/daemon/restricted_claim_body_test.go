package daemon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRestrictedPrebuiltClaimBodyRefusesOutsideRegistration(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"foreign daemon", map[string]any{"daemon_id": "foreign", "runtime_ids": []string{"runtime"}}},
		{"non-string daemon", map[string]any{"daemon_id": 1, "runtime_ids": []string{"runtime"}}},
		{"untyped runtimes", map[string]any{"daemon_id": "daemon", "runtime_ids": []any{"runtime"}}},
		{"empty runtimes", map[string]any{"daemon_id": "daemon", "runtime_ids": []string{}}},
		{"foreign runtime", map[string]any{"daemon_id": "daemon", "runtime_ids": []string{"foreign"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := d27AckClient(t)
			calls := 0
			c.client.Transport = startTaskTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("unexpected transport")
			})
			if _, err := c.claimTasksWithBody(context.Background(), tc.body); !errors.Is(err, errRestrictedClaimProtocol) {
				t.Fatalf("claim error = %v, want restricted protocol refusal", err)
			}
			if calls != 0 {
				t.Fatalf("invalid claim reached transport %d times", calls)
			}
		})
	}
}

func TestRestrictedPrebuiltClaimBodyRechecksRegistrationAfterDelivery(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "matching registration"
		if changed {
			name = "registration changed during request"
		}
		t.Run(name, func(t *testing.T) {
			c, _ := d27AckClient(t)
			if !c.acceptRestrictedAck(c.restrictedCapture(false), "runtime", d27Ack()) {
				t.Fatal("could not seed matching acknowledgement")
			}
			calls := 0
			c.client.Transport = startTaskTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/api/daemon/tasks/claim" {
					t.Fatalf("unexpected endpoint %s", r.URL.Path)
				}
				if changed {
					c.resetRestrictedRegistration()
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"tasks":[]}`))}, nil
			})
			_, err := c.claimTasksWithBody(context.Background(), claimTasksBody("daemon", []string{"runtime"}, 1))
			if changed && !errors.Is(err, errRestrictedClaimProtocol) {
				t.Fatalf("registration change was accepted: %v", err)
			}
			if !changed && err != nil {
				t.Fatalf("matching registration rejected: %v", err)
			}
			if calls != 1 {
				t.Fatalf("claim transport calls = %d, want 1", calls)
			}
		})
	}
}
