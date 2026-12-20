package api

// ResetOAuthLimit clears the per-address limit on the public OAuth endpoints: every test calls from
// the same address, and together they pass it.
func ResetOAuthLimit() {
	oauthLimit.mu.Lock()
	defer oauthLimit.mu.Unlock()
	oauthLimit.hits = nil
}
