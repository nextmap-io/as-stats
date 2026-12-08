package config

import "testing"

func TestParsePrefixList(t *testing.T) {
	got, err := parsePrefixList(" 172.18.0.1, 10.0.0.0/8 ,::ffff:192.0.2.0/120, fd00::/8")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"172.18.0.1/32", "10.0.0.0/8", "192.0.2.0/24", "fd00::/8"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("entry %d = %s, want %s", i, got[i], want[i])
		}
	}
	if got, err := parsePrefixList(""); err != nil || got != nil {
		t.Errorf("empty = %v, %v", got, err)
	}
	for _, bad := range []string{"nope", "10.0.0.0/33", "::ffff:0.0.0.0/64", "fe80::1%eth0"} {
		if _, err := parsePrefixList(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
