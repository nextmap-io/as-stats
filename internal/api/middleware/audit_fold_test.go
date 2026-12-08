package middleware

import (
	"strings"
	"testing"
)

// encoding/json matches "headerſ" (U+017F) to a Headers field; the redaction
// must treat it as "headers" too.
func TestRedactAuditParamsFoldedKeys(t *testing.T) {
	out := redactAuditParams(`{"name":"x","headerſ":{"Authorization":"Bearer s3cret"},"ſecret":"s3cret"}`, true)
	if strings.Contains(out, "s3cret") {
		t.Fatalf("secret kept: %s", out)
	}
}
