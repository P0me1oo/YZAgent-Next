package privacy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPolicyCheckOmitsUnchangedKeysAndCarriesReport(t *testing.T) {
	key := testKey(t)
	var revision int64 = 1
	enabled := true
	var received Report
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Revision int64  `json:"privacy_revision"`
			Report   Report `json:"privacy_report"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		received = in.Report
		data := map[string]any{"version": 1, "revision": revision, "enabled": enabled, "unchanged": in.Revision == revision}
		if in.Revision != revision {
			data["keys"] = []Key{key}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	b := Bootstrap{URL: server.URL, MachineID: 7, Token: "test-only"}
	state, _, err := Fetch(t.Context(), b, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	RecordReport(b, "", Report{Revision: 1, Phase: "protected", KeyID: state.current})
	changed, err := Check(t.Context(), b, "")
	if err != nil || changed || received.Phase != "protected" || CachedAuthenticatedState(b, "") != state {
		t.Fatal("unchanged check lost state", err)
	}
	revision = 2
	enabled = false
	changed, err = Check(t.Context(), b, "")
	if err != nil || !changed || !NeedsApply(b, "") || CachedAuthenticatedState(b, "") == nil {
		t.Fatal("disabled policy lost recovery", err)
	}
	RecordReport(b, "", Report{Revision: 2, Phase: "disabled"})
	if _, ok := AppliedPolicy(b); !ok {
		t.Fatal("completed disable not recognized")
	}
}
