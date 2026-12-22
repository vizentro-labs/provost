package notify

import (
	"encoding/json"
	"strings"
	"testing"
)

// Ticket text comes from end users: it must not mention a channel or hide where a link goes.
func TestChatBodiesNeutraliseMarkup(t *testing.T) {
	m := Message{Number: "INC-1", Title: "<!channel> [Reset password](https://evil.example)", Headline: "New", Lines: []string{"[a](https://evil.example)"}}
	var slack struct{ Text string }
	if err := json.Unmarshal(slackBody(m), &slack); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(slack.Text, "<!channel>") {
		t.Errorf("slack text: %q", slack.Text)
	}
	if b := string(teamsBody(m)); strings.Contains(b, "](") {
		t.Errorf("teams body: %s", b)
	}
}
