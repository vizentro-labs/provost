package auth

import "testing"

func TestPasswordHashing(t *testing.T) {
	h := HashPassword("correct horse battery")
	if !VerifyPassword(h, "correct horse battery") {
		t.Fatal("the right password must verify")
	}
	for _, bad := range []string{"", "Correct horse battery", "correct horse batter"} {
		if VerifyPassword(h, bad) {
			t.Fatalf("%q must not verify", bad)
		}
	}
	if HashPassword("correct horse battery") == h {
		t.Fatal("each hash needs its own salt")
	}
	if VerifyPassword("not-a-hash", "x") || VerifyPassword("", "") {
		t.Fatal("malformed hashes must never verify")
	}
	if CheckPasswordRules("short") == "" || CheckPasswordRules("            ") == "" || CheckPasswordRules("long enough password") != "" {
		t.Fatal("password rules")
	}
}
