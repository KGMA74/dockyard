package store

import (
	"encoding/json"
	"slices"
	"testing"
)

// Rules written before claims took lists must read the same, and a rule
// with one value per claim must be written as before.
func TestClaimValuesJSON(t *testing.T) {
	var id RobotIdentity
	if err := json.Unmarshal([]byte(`{"issuer":"i","audience":"a","claims":{"repository":"me/x","ref":["refs/tags/v*","refs/heads/main"]}}`), &id); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(id.Claims["repository"], ClaimValues{"me/x"}) || len(id.Claims["ref"]) != 2 {
		t.Fatalf("claims = %v", id.Claims)
	}
	raw, _ := json.Marshal(id.Claims)
	if string(raw) != `{"ref":["refs/tags/v*","refs/heads/main"],"repository":"me/x"}` {
		t.Errorf("written as %s", raw)
	}
	if err := json.Unmarshal([]byte(`{"claims":{"repository":3}}`), &id); err == nil {
		t.Error("a number was read as a claim value")
	}
}
