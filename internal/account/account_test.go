package account

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type fakeKeychain struct {
	values              map[string]string
	adds, deletes       int
	failAdd, failDelete bool
}

func (k *fakeKeychain) get(s string) (string, error) { return k.values[s], nil }
func (k *fakeKeychain) add(s, p string) error {
	k.adds++
	if k.failAdd {
		return errors.New("duplicate")
	}
	k.values[s] = p
	return nil
}
func (k *fakeKeychain) delete(s string) error {
	k.deletes++
	if k.failDelete {
		return errors.New("denied")
	}
	delete(k.values, s)
	return nil
}
func setup(t *testing.T) (string, *fakeKeychain) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	oldDir, oldKey, oldWrite := configDir, keychain, writeIndex
	t.Cleanup(func() { configDir, keychain, writeIndex = oldDir, oldKey, oldWrite })
	configDir = func() (string, error) { return path, nil }
	key := &fakeKeychain{values: map[string]string{}}
	keychain = key
	return path, key
}
func TestNormalize(t *testing.T) {
	if v, e := Normalize("ME@YMAIL.COM"); e != nil || v != "me@ymail.com" {
		t.Fatal(v, e)
	}
	for _, s := range []string{"x", "a@localhost", "a@-y.com", "a@y..com", "..a@y.com", "a.@y.com", "a@y.com\n", "a@y.com b@y.com", "Name <a@y.com>", "é@y.com", strings.Repeat("a", 65) + "@y.com"} {
		if _, e := Normalize(s); e == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
func TestReadOnlyAndLifecycle(t *testing.T) {
	path, k := setup(t)
	if a, e := List(); e != nil || len(a) != 0 {
		t.Fatal(a, e)
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("read created directory")
	}
	if _, e := Resolve(""); e == nil {
		t.Fatal("empty registry resolved")
	}
	if e := Save("ME@yahoo.com", "synthetic"); e != nil {
		t.Fatal(e)
	}
	if a, e := Resolve(""); e != nil || a != "me@yahoo.com" {
		t.Fatal(a, e)
	}
	if p, e := Password("ME@yahoo.com"); e != nil || p != "synthetic" {
		t.Fatal(p, e)
	}
	if e := Save("me@yahoo.com", "two"); e == nil || k.adds != 1 {
		t.Fatal("duplicate reached keychain")
	}
	b, e := os.ReadFile(filepath.Join(path, "accounts.json"))
	if e != nil || strings.Contains(string(b), "synthetic") {
		t.Fatal("secret in index", e)
	}
	for _, p := range []string{path, filepath.Join(path, "accounts.json"), filepath.Join(path, "accounts.lock")} {
		s, e := os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		expected := os.FileMode(0600)
		if p == path {
			expected = 0700
		}
		if s.Mode().Perm() != expected {
			t.Fatal(p, s.Mode())
		}
	}
	if e := Save("other@yahoo.com", "two"); e != nil {
		t.Fatal(e)
	}
	if _, e := Resolve(""); e == nil {
		t.Fatal("ambiguous selection")
	}
	if _, e := Resolve("missing@yahoo.com"); e == nil {
		t.Fatal("unregistered")
	}
	if e := Forget("ME@yahoo.com"); e != nil {
		t.Fatal(e)
	}
	if a, e := Resolve(""); e != nil || a != "other@yahoo.com" {
		t.Fatal(a, e)
	}
	if e := Forget("orphan@yahoo.com"); e != nil {
		t.Fatal(e)
	}
}
func TestRollback(t *testing.T) {
	_, k := setup(t)
	writeIndex = func(string, []string) error { return errors.New("disk") }
	if e := Save("a@yahoo.com", "synthetic"); e == nil || !strings.Contains(e.Error(), "new credential was removed") || k.deletes != 1 {
		t.Fatal(e, k.deletes)
	}
	k.failDelete = true
	if e := Save("a@yahoo.com", "synthetic"); e == nil || !strings.Contains(e.Error(), "rollback failed") {
		t.Fatal(e)
	}
}
func TestInvalidStorageBlocksKeychain(t *testing.T) {
	path, k := setup(t)
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	index := filepath.Join(path, "accounts.json")
	for _, s := range []string{"broken", "{}", "null", "[] []", `["A@yahoo.com"]`, `["a@yahoo.com","a@yahoo.com"]`, `[null]`} {
		if e := os.WriteFile(index, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
		if e := Save("a@yahoo.com", "synthetic"); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
	os.Remove(index)
	if e := os.Symlink(filepath.Join(path, "missing"), index); e != nil {
		t.Fatal(e)
	}
	if _, e := List(); e == nil {
		t.Fatal("symlink accepted")
	}
	if k.adds != 0 {
		t.Fatal("keychain accessed")
	}
}
func TestSecretValidation(t *testing.T) {
	_, k := setup(t)
	for _, s := range []string{"", "x\n", "x\x00", "\xff"} {
		if e := Save("a@yahoo.com", s); e == nil {
			t.Fatal("accepted invalid secret")
		}
	}
	if k.adds != 0 {
		t.Fatal("keychain accessed")
	}
}
func TestStatus(t *testing.T) {
	if status(0) != nil {
		t.Fatal("success")
	}
	for _, s := range []int32{-25300, -25299, -25308, -25293, -128, -99} {
		if status(s) == nil {
			t.Fatal(s)
		}
	}
}
func TestDeletePartialFailure(t *testing.T) {
	_, k := setup(t)
	if e := Save("a@yahoo.com", "synthetic"); e != nil {
		t.Fatal(e)
	}
	k.failDelete = true
	if e := Forget("a@yahoo.com"); e == nil {
		t.Fatal("missing failure")
	}
	if a, e := List(); e != nil || len(a) != 1 {
		t.Fatal(a, e)
	}
	k.failDelete = false
	writeIndex = func(string, []string) error { return errors.New("disk") }
	if e := Forget("a@yahoo.com"); e == nil || !strings.Contains(e.Error(), "Credential removed") {
		t.Fatal(e)
	}
}

func TestReadsPreserveModesAndRejectLinks(t *testing.T) {
	path, _ := setup(t)
	if e := os.Mkdir(path, 0755); e != nil {
		t.Fatal(e)
	}
	index := filepath.Join(path, "accounts.json")
	if e := os.WriteFile(index, []byte(`["a@yahoo.com"]`), 0644); e != nil {
		t.Fatal(e)
	}
	// Set the fixture explicitly even when the test runner uses umask 077.
	if e := os.Chmod(index, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := Resolve(""); e != nil {
		t.Fatal(e)
	}
	s, e := os.Stat(index)
	if e != nil || s.Mode().Perm() != 0644 {
		t.Fatal(s, e)
	}
	if _, e := os.Stat(filepath.Join(path, "accounts.lock")); !os.IsNotExist(e) {
		t.Fatal("read created lock")
	}
	if e := os.Link(index, filepath.Join(path, "hardlink")); e != nil {
		t.Fatal(e)
	}
	if _, e := List(); e == nil {
		t.Fatal("hardlink accepted")
	}
	os.Remove(filepath.Join(path, "hardlink"))
	if e := os.Symlink(index, filepath.Join(path, "accounts.lock")); e != nil {
		t.Fatal(e)
	}
	if e := Save("b@yahoo.com", "synthetic"); e == nil {
		t.Fatal("symlink lock accepted")
	}
}
func TestKeychainAddFailureDoesNotRollBack(t *testing.T) {
	_, k := setup(t)
	k.failAdd = true
	if e := Save("a@yahoo.com", "synthetic"); e == nil {
		t.Fatal("missing add failure")
	}
	if k.deletes != 0 {
		t.Fatal("deleted existing credential")
	}
}

func TestAccountFilesRejectPipes(t *testing.T) {
	for _, name := range []string{"accounts.json", "accounts.lock"} {
		t.Run(name, func(t *testing.T) {
			root, _ := setup(t)
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(root, name), 0600); err != nil {
				t.Fatal(err)
			}
			if err := Save("a@yahoo.com", "synthetic"); err == nil {
				t.Fatal("accepted pipe")
			}
		})
	}
}
