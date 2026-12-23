package tailscale

import (
	"encoding/json"
	"testing"
)

const ourRule = `{"TCP":{"8080":{"HTTP":true}},"Web":{"host.example.ts.net:8080":` +
	`{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8080"}}}}}`

// A wrong answer here would replace or remove a rule of the user.
func TestClaim(t *testing.T) {
	const name = "host.example.ts.net"
	ours := Published{Name: name, Ports: []int{8080}}
	tests := map[string]struct {
		rules     string
		published Published
		name      string
		free      bool
	}{
		"nothing":       {`{}`, Published{}, name, true},
		"another port":  {`{"TCP":{"443":{"HTTPS":true}}}`, Published{}, name, true},
		"ours":          {ourRule, ours, name, true},
		"ours, renamed": {ourRule, ours, "new.example.ts.net", true},
		"renamed, new name taken": {`{"TCP":{"8080":{"HTTP":true}},"Web":{` +
			`"host.example.ts.net:8080":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8080"}}},` +
			`"new.example.ts.net:8080":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:3000"}}}}}`,
			ours, "new.example.ts.net", false},
		"same as ours": {ourRule, Published{}, name, true},
		"TCP forward":  {`{"TCP":{"8080":{"TCPForward":"127.0.0.1:22"}}}`, ours, name, false},
		"foreground":   {`{"Foreground":{"a":` + ourRule + `}}`, ours, name, false},
		"Funnel":       {`{"AllowFunnel":{"host.example.ts.net:8080":true}}`, ours, name, false},
		"changed target": {`{"TCP":{"8080":{"HTTP":true}},"Web":{"host.example.ts.net:8080":` +
			`{"Handlers":{"/":{"Proxy":"http://127.0.0.1:3000"}}}}}`, ours, name, false},
	}
	for title, test := range tests {
		t.Run(title, func(t *testing.T) {
			var current rules
			if err := json.Unmarshal([]byte(test.rules), &current); err != nil {
				t.Fatal(err)
			}
			claimed, err := current.claim([]int{8080}, test.published, test.name)
			if (err == nil) != test.free {
				t.Errorf("got %v, want free %t", err, test.free)
			}
			if title == "same as ours" && len(claimed) > 0 {
				t.Error("claims a rule that somebody else made")
			}
		})
	}
}
