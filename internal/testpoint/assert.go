package testpoint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// assertJSON checks the value at a dotted path in a Report (e.g.
// "inventory.bios") against want, given as decoded JSON (map[string]any,
// []any, float64, string, bool). A key absent from want must be absent from
// the Report.
func assertJSON(t *testing.T, r Report, path string, want any) {
	t.Helper()
	var got any = r.Fields
	for _, key := range strings.Split(path, ".") {
		obj, ok := got.(map[string]any)
		if !ok {
			t.Errorf("%s: %s is missing", r.File, path)
			return
		}
		got, ok = obj[key]
		if !ok {
			t.Errorf("%s: %s is missing", r.File, path)
			return
		}
	}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", "  ")
		w, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("%s: %s =\n%s\nwant\n%s", r.File, path, g, w)
	}
}
