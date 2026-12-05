package secrets

import "testing"

const (
	oldKey = "old-key-old-key-old-key-old-key"
	newKey = "new-key-new-key-new-key-new-key"
)

func TestRotation(t *testing.T) {
	aad := []byte("provider-1")
	old, _ := New(oldKey)
	sealed := old.Seal([]byte("s3cret"), aad)

	nb, _ := New(newKey)
	if _, err := nb.Open(sealed, aad); err == nil {
		t.Fatal("new key alone must not read old data")
	}
	rot, _ := New(newKey, oldKey)
	if p, err := rot.Open(sealed, aad); err != nil || string(p) != "s3cret" {
		t.Fatalf("previous key should still decrypt: %v", err)
	}
	re, changed, err := rot.Rekey(sealed, aad)
	if err != nil || !changed {
		t.Fatalf("rekey: %v %v", changed, err)
	}
	if p, err := nb.Open(re, aad); err != nil || string(p) != "s3cret" {
		t.Fatal("after rekey the new key alone must decrypt")
	}
	if _, changed, _ := rot.Rekey(re, aad); changed {
		t.Fatal("rekey must be idempotent")
	}
	if _, _, err := rot.Rekey(sealed, []byte("other")); err == nil {
		t.Fatal("wrong aad must fail")
	}
	if _, err := New("short"); err == nil {
		t.Fatal("short key accepted")
	}
	if _, err := New(newKey, "short"); err == nil {
		t.Fatal("short previous key accepted")
	}
}
