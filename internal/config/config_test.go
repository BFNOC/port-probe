package config

import (
	"reflect"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestTimeoutParsing(t *testing.T) {
	cases := map[string]time.Duration{
		"timeout: 5":      5 * time.Second,
		"timeout: 300ms":  300 * time.Millisecond,
		`timeout: "1.5s"`: 1500 * time.Millisecond,
	}
	for in, want := range cases {
		var c Config
		if err := yaml.Unmarshal([]byte(in), &c); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := time.Duration(c.Timeout); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{"timeout: abc", "timeout: 1.5"} {
		var c Config
		if err := yaml.Unmarshal([]byte(in), &c); err == nil {
			t.Errorf("%q: want error, got %s", in, time.Duration(c.Timeout))
		}
	}
}

func TestAllPortsDedupes(t *testing.T) {
	c := Config{Ports: []PortRange{{Start: 10, End: 12}, {Start: 5, End: 5}, {Start: 11, End: 13}}}
	if got, want := c.AllPorts(), []int{5, 10, 11, 12, 13}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
