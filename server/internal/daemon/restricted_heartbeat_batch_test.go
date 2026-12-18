package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/pkg/protocol"
)

func TestRestrictedHeartbeatBatchAcknowledgementScope(t *testing.T) {
	valid := *d27Ack()
	other := valid
	other.RuntimeID = "other"
	for _, tc := range []struct {
		name         string
		rows         []HeartbeatResponse
		badEnvelope  bool
		registration bool
		unsupported  bool
		wantAck      bool
	}{
		{name: "matching", rows: []HeartbeatResponse{valid}, wantAck: true},
		{name: "unrequested row is ignored", rows: []HeartbeatResponse{other, valid}, wantAck: true},
		{name: "missing row revokes prior ack"},
		{name: "foreign row revokes prior ack", rows: []HeartbeatResponse{other}},
		{name: "missing capability", rows: []HeartbeatResponse{{RuntimeID: "runtime", Status: "ok"}}},
		{name: "denied", rows: []HeartbeatResponse{{RuntimeID: "runtime", Status: protocol.HeartbeatStatusDenied}}},
		{name: "gone", rows: []HeartbeatResponse{{RuntimeID: "runtime", Status: protocol.HeartbeatStatusRuntimeGone, RuntimeGone: true}}},
		{name: "duplicate row", rows: []HeartbeatResponse{valid, valid}},
		{name: "invalid envelope", rows: []HeartbeatResponse{valid}, badEnvelope: true},
		{name: "registration changed", rows: []HeartbeatResponse{valid}, registration: true},
		{name: "old server", unsupported: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := d27AckClient(t)
			c.restricted.runtimes["other"] = true
			if !c.acceptRestrictedAck(c.restrictedCapture(false), "runtime", d27Ack()) {
				t.Fatal("could not seed prior acknowledgement")
			}
			c.client.Transport = startTaskTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "fixture.invalid" || r.URL.Path != "/api/daemon/heartbeat" {
					t.Fatalf("unexpected synthetic request %s", r.URL)
				}
				var request protocol.DaemonHeartbeatBatchRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				if len(request.RuntimeIDs) != 1 || request.RuntimeIDs[0] != "runtime" || request.Reason != protocol.HeartbeatReasonWSAckStale {
					t.Fatalf("unexpected heartbeat request: %+v", request)
				}
				if tc.registration {
					c.resetRestrictedRegistration()
					c.restricted.runtimes = map[string]bool{"runtime": true, "other": true}
				}
				if tc.unsupported {
					return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"runtime_id is required"}`))}, nil
				}
				response := HeartbeatBatchResponse{Status: "ok", Runtimes: tc.rows}
				if tc.badEnvelope {
					response.Status = "error"
				}
				data, err := json.Marshal(response)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(data)))}, nil
			})
			_, err := c.SendHeartbeatBatch(context.Background(), []string{"runtime"}, protocol.HeartbeatReasonWSAckStale)
			if tc.unsupported {
				if !errors.Is(err, errHeartbeatBatchUnsupported) {
					t.Fatalf("old server error = %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			capture := c.restrictedCapture(false)
			if got := c.requireRestrictedAck(capture, []string{"runtime"}) == nil; got != tc.wantAck {
				t.Fatalf("runtime acknowledgement = %v, want %v", got, tc.wantAck)
			}
			if c.requireRestrictedAck(capture, []string{"other"}) == nil {
				t.Fatal("response admitted an unrequested runtime")
			}
		})
	}
}

func TestRestrictedClientDoesNotAdvertiseGithubStar(t *testing.T) {
	c, _ := d27AckClient(t)
	for _, ws := range []bool{false, true} {
		capabilities := strings.Split(c.clientCapabilities(ws), ",")
		for _, capability := range capabilities {
			if capability == protocol.DaemonCapabilityGithubStarV1 {
				t.Fatal("restricted client advertises host GitHub access")
			}
		}
		if !strings.Contains(c.clientCapabilities(ws), protocol.DaemonCapabilityRestrictedBriefClaimsV1) {
			t.Fatal("restricted claim negotiation was removed")
		}
	}
	if !strings.Contains(NewClient("https://fixture.invalid").clientCapabilities(true), protocol.DaemonCapabilityGithubStarV1) {
		t.Fatal("ordinary client lost GitHub star support")
	}
}
