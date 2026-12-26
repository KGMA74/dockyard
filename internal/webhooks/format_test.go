package webhooks

import (
	"strings"
	"testing"
)

// flowpay exists in Rust and in Python: a chat message must say which one.
func TestChatMessageNamesTheLibraryFormat(t *testing.T) {
	for payload, want := range map[string]string{
		`{"type":"package","name":"flowpay","repo":"pkg/cargo/flowpay","tag":"0.1.0-rc.3","actor":"robot+sdk"}`: "Dockyard: package flowpay:0.1.0-rc.3 (cargo) by robot+sdk",
		`{"type":"package","name":"flowpay","repo":"pkg/pypi/flowpay","tag":"0.1.0rc3"}`:                        "Dockyard: package flowpay:0.1.0rc3 (pypi)",
		`{"type":"push","name":"team/app","tag":"1.0"}`:                                                         "Dockyard: push team/app:1.0",
	} {
		if got := wrapText(payload, "text"); !strings.Contains(got, want) {
			t.Errorf("wrapText(%s) = %s, want %q", payload, got, want)
		}
	}
}
