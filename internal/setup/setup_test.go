package setup

import (
	"errors"
	"testing"
)

func TestSetupVerifiesBeforeSaving(t *testing.T) {
	for _, tc := range []struct {
		name, email, password, fail, want, steps string
	}{
		{"normal", "Me@example.org", "abcd efgh ijkl mnop", "", "success", "lvs"},
		{"spaced", "me@example.org", "abcd\u00a0efgh\u202fijkl mnop", "", "success", "lvs"},
		{"mismatch", "you@example.org", "abcdefghijklmnop", "", "address", ""},
		{"bad address", "broken", "abcdefghijklmnop", "", "address", ""},
		{"bad input", "me@example.org", "abcd\nefghijklmnop", "", "password", ""},
		{"empty", "me@example.org", "", "", "password", ""},
		{"short", "me@example.org", "abcd", "", "password", ""},
		{"bad index", "me@example.org", "abcdefghijklmnop", "list", "storage", "l"},
		{"registered", "me@example.org", "abcdefghijklmnop", "exists", "duplicate", "l"},
		{"failed login", "me@example.org", "abcdefghijklmnop", "verify", "verify", "lv"},
		{"keychain denied", "me@example.org", "abcdefghijklmnop", "save", "storage", "lvs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := ""
			failure := errors.New("synthetic error")
			check := func(a, p string) {
				if a != "me@example.org" || p != "abcdefghijklmnop" {
					t.Fatal("incorrect credential")
				}
			}
			s := session{pinned: "me@example.org", timeout: 12, services: services{
				list: func() ([]string, error) {
					steps += "l"
					switch tc.fail {
					case "exists":
						return []string{"me@example.org"}, nil
					case "list":
						return nil, failure
					}
					return nil, nil
				},
				verify: func(a, p string, n int) (bool, error) {
					steps += "v"
					check(a, p)
					if n != 12 {
						t.Fatal(n)
					}
					if tc.fail == "verify" {
						return false, failure
					}
					return false, nil
				},
				save: func(a, p string) error {
					steps += "s"
					check(a, p)
					if tc.fail == "save" {
						return failure
					}
					return nil
				},
			}}
			if got := s.connect(tc.email, tc.password); got != tc.want {
				t.Fatal(got)
			}
			if tc.want == "success" {
				if s.registered != "me@example.org" || s.connect(tc.email, tc.password) != "success" {
					t.Fatal("missing registration")
				}
			} else if s.registered != "" {
				t.Fatal("unexpected registration")
			}
			if steps != tc.steps {
				t.Fatal(steps)
			}
		})
	}
}

func TestSetupReportsLatestAttempt(t *testing.T) {
	old := errors.New("previous connection error")
	s := session{services: services{
		list:   func() ([]string, error) { return []string{"existing@example.org"}, nil },
		verify: func(string, string, int) (bool, error) { return false, old },
	}}
	if got := s.connect("new@example.org", "abcdefghijklmnop"); got != "verify" || s.failure != old {
		t.Fatal(got)
	}
	for _, tc := range []struct{ address, pass, code string }{
		{"existing@example.org", "abcdefghijklmnop", "duplicate"},
		{"bad", "abcdefghijklmnop", "address"},
		{"new@example.org", "short", "password"},
	} {
		previous := s.failure
		if got := s.connect(tc.address, tc.pass); got != tc.code || s.failure == nil || s.failure == previous {
			t.Fatal(got)
		}
	}
}
