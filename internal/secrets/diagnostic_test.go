package secrets

import (
	"runtime"
	"strings"
	"testing"
)

// Le diagnostic ne lit que la version et le nombre d'identifiants (Windows),
// rien ailleurs ; il n'ecrit jamais dans le coffre.
func TestDiagnostic(t *testing.T) {
	d := Diagnostic()
	if runtime.GOOS != "windows" {
		if d != "" {
			t.Fatalf("diagnostic hors Windows : %q", d)
		}
		return
	}
	if !strings.HasPrefix(d, "Windows ") || !strings.Contains(d, "identifiants") {
		t.Fatalf("diagnostic : %q", d)
	}
	t.Log(d)
}
