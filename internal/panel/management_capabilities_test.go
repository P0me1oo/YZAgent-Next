package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestMachineControlCapabilitiesPreserveLegacyManagement(t *testing.T) {
	for _, upgrade := range []bool{false, true} {
		server, client := newTestServer(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Manageable bool                   `json:"manageable"`
				Management ManagementCapabilities `json:"management"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Management.Version != 1 || !body.Management.Restart.Supported || body.Management.Upgrade.Supported != upgrade || body.Manageable != upgrade {
				t.Errorf("capability report or legacy compatibility incorrect: %+v", body)
			}
			w.Write([]byte(`{}`))
		})
		capabilities := ManagementCapabilities{Version: 1, Restart: ManagementCapability{Supported: true}, Upgrade: ManagementCapability{Supported: upgrade}}
		if !upgrade {
			capabilities.Upgrade.Reason = "installation_invalid"
		}
		_, _, err := client.ExchangeMachineControlCapabilities(context.Background(), "v2.58.0", "boot", capabilities, nil, nil)
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}
