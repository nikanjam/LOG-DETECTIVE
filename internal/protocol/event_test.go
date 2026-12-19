package protocol

import "testing"

func TestEventIDStableAndDistinct(t *testing.T) {
	a := EventID("agent", "src", 1, "10", "hello")
	b := EventID("agent", "src", 1, "10", "hello")
	if a != b {
		t.Fatalf("event id changed across reread: %s vs %s", a, b)
	}
	c := EventID("agent", "src", 1, "11", "hello")
	if a == c {
		t.Fatal("different offsets must not share an event id")
	}
	d := EventID("agent", "src", 2, "10", "hello")
	if a == d {
		t.Fatal("generation change must produce a new event id")
	}
}

func TestSourceIDStable(t *testing.T) {
	a := SourceID("file", "/var/log/nginx/error.log")
	b := SourceID("file", "/var/log/nginx/error.log")
	if a != b || a == "" {
		t.Fatalf("unstable source id %q %q", a, b)
	}
}
