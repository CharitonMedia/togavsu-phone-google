package acceptance

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	phonegoogle "github.com/CharitonMedia/togavsu-phone-google"
)

func TestInstalledNetworkApprovals(t *testing.T) {
	k := newKit(t)
	r := k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/"+phonegoogle.ID, nil)
	var installed struct {
		Permissions []struct {
			Scope    string `json:"scope"`
			Required bool   `json:"required"`
			Approved bool   `json:"approved"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(r.Body), &installed); err != nil {
		t.Fatal(err)
	}
	// The new core asks for network decisions alongside API permissions.
	// Optional capture hosts must remain optional, and no wildcard is needed.
	want := map[string]bool{
		"network:oauth2.googleapis.com:443":          true,
		"network:www.googleapis.com:443":             true,
		"network:meet.googleapis.com:443":            true,
		"network:admin.googleapis.com:443":           true,
		"network:workspaceevents.googleapis.com:443": false,
		"network:pubsub.googleapis.com:443":          false,
	}
	for _, permission := range installed.Permissions {
		if !strings.HasPrefix(permission.Scope, "network:") && !strings.HasPrefix(permission.Scope, "network-setting:") {
			continue
		}
		required, ok := want[permission.Scope]
		if !ok || permission.Required != required || !permission.Approved {
			t.Errorf("unexpected network approval: %+v", permission)
		}
		delete(want, permission.Scope)
	}
	if len(want) != 0 {
		t.Errorf("missing network approvals: %v", want)
	}
	if got := k.Last(phonegoogle.ID).Egress; got != "proxy" {
		t.Errorf("deployed egress = %q, want proxy", got)
	}
}
