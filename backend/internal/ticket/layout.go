package ticket

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Block is one piece of a request form, in the order people see it. "summary",
// "requester", "details" and "files" are the built-in parts; "field" asks a
// custom field; "heading", "text" and "divider" only explain or separate.
// Label, Help and Placeholder override the wording on this form alone, and
// Choices narrows a pick-one or pick-several question to some of its answers.
// "page" starts a new page; its Text is the page title.
type Block struct {
	Type        string   `json:"type"`
	Key         string   `json:"key,omitempty"`
	Label       string   `json:"label,omitempty"`
	Help        string   `json:"help,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Text        string   `json:"text,omitempty"`
	Half        bool     `json:"half,omitempty"`
	Display     string   `json:"display,omitempty"` // "radio" shows a single choice as buttons
	ShowIf      *ShowIf  `json:"show_if,omitempty"`
	Choices     []string `json:"choices,omitempty"`
	Required    bool     `json:"required,omitempty"` // file uploads only; questions use form_required
}

// ShowIf hides a block until another question on the form has this answer.
type ShowIf struct {
	Key    string `json:"key"`
	Equals string `json:"equals"`
}

var blockTypes = []string{"summary", "requester", "details", "files", "field", "heading", "text", "divider", "page"}

// CheckLayout reports the first thing wrong with a layout, or "".
func CheckLayout(blocks []Block) string {
	if len(blocks) > 100 {
		return "at most 100 blocks"
	}
	once, asked := map[string]bool{}, map[string]bool{}
	for _, b := range blocks {
		if b.Type == "field" {
			if b.Key == "" || asked[b.Key] {
				return "each question can be used once"
			}
			asked[b.Key] = true
		}
	}
	for i, b := range blocks {
		at := fmt.Sprintf("block %d: ", i+1)
		if !slices.Contains(blockTypes, b.Type) {
			return at + "unknown type " + b.Type
		}
		if slices.Contains([]string{"summary", "requester", "details", "files"}, b.Type) {
			if once[b.Type] {
				return at + b.Type + " can appear only once"
			}
			once[b.Type] = true
		}
		if len([]rune(b.Label)) > 200 || len([]rune(b.Placeholder)) > 200 || len([]rune(b.Help)) > 500 || len([]rune(b.Text)) > 2000 {
			return at + "text is too long"
		}
		if (b.Type == "heading" || b.Type == "text") && strings.TrimSpace(b.Text) == "" {
			return at + "write something or remove it"
		}
		if len(b.Choices) > 200 || (len(b.Choices) > 0 && b.Type != "field") {
			return at + "only a question can narrow its choices"
		}
		if b.Required && b.Type != "files" {
			return at + "mark questions as required with form_required"
		}
		if b.Display != "" && b.Display != "radio" {
			return at + "unknown display " + b.Display
		}
		if c := b.ShowIf; c != nil && (!asked[c.Key] || c.Key == b.Key || c.Equals == "") {
			return at + "\"show only if\" must name another question on this form and an answer"
		}
	}
	return ""
}

// Hidden reports whether the form hides the question for these answers.
func Hidden(blocks []Block, key string, answers map[string]json.RawMessage) bool {
	i := slices.IndexFunc(blocks, func(b Block) bool { return b.Type == "field" && b.Key == key })
	return i >= 0 && blockHidden(blocks[i], answers)
}

func blockHidden(b Block, answers map[string]json.RawMessage) bool {
	c := b.ShowIf
	if c == nil {
		return false
	}
	var v any
	_ = json.Unmarshal(answers[c.Key], &v)
	if list, ok := v.([]any); ok {
		return !slices.ContainsFunc(list, func(x any) bool { return fmt.Sprint(x) == c.Equals })
	}
	return v == nil || fmt.Sprint(v) != c.Equals
}
