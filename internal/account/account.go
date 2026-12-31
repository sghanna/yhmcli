// Package account stores account names locally and passwords only in macOS Keychain.
package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
)

const service = "com.github.sghanna.yhmcli.app-password.v1"

var emailPattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+/=?^_`{|}~.-]+@[A-Za-z0-9.-]+$")
var configDir = func() (string, error) { h, e := os.UserHomeDir(); return filepath.Join(h, ".config", "yhmcli"), e }

type credentialStore interface {
	get(string) (string, error)
	add(string, string) error
	delete(string) error
}

var keychain credentialStore = nativeKeychain{}
var writeIndex = writeEntries

func Normalize(email string) (string, error) {
	if len(email) > 254 || !emailPattern.MatchString(email) {
		return "", errors.New("Enter one ASCII email address without spaces or display names.")
	}
	p := strings.Split(email, "@")
	local, domain := p[0], p[1]
	labels := strings.Split(domain, ".")
	if len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") || len(labels) < 2 {
		return "", errors.New("Enter a valid email address.")
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-") {
			return "", errors.New("Enter a valid email address.")
		}
	}
	return strings.ToLower(email), nil
}
func owned(info os.FileInfo, directory bool) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Getuid()) && ((directory && info.IsDir()) || (!directory && info.Mode().IsRegular() && st.Nlink == 1))
}
func directory(path string) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !owned(info, true) {
		return errors.New("Account directory must be an owned, real directory.")
	}
	return nil
}
func readEntries(path string) ([]string, error) {
	fd, e := syscall.Open(filepath.Join(path, "accounts.json"), syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return []string{}, nil
	}
	if e != nil {
		return nil, errors.New("Cannot read the local account index. Check its permissions.")
	}
	f := os.NewFile(uintptr(fd), "accounts.json")
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !owned(info, false) {
		return nil, errors.New("Account index must be an owned regular file.")
	}
	var entries []string
	d := json.NewDecoder(io.LimitReader(f, 1024*1024))
	if e = d.Decode(&entries); e != nil || entries == nil {
		return nil, errors.New("Local account index is invalid. Repair it before continuing.")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return nil, errors.New("Local account index is invalid. Repair it before continuing.")
	}
	seen := map[string]bool{}
	for _, v := range entries {
		n, e := Normalize(v)
		if e != nil || n != v || seen[v] {
			return nil, errors.New("Local account index is invalid. Repair it before continuing.")
		}
		seen[v] = true
	}
	sort.Strings(entries)
	return entries, nil
}
func List() ([]string, error) {
	path, e := configDir()
	if e != nil {
		return nil, e
	}
	e = directory(path)
	if errors.Is(e, os.ErrNotExist) {
		return []string{}, nil
	}
	if e != nil {
		return nil, e
	}
	return readEntries(path)
}
func Resolve(email string) (string, error) {
	entries, e := List()
	if e != nil {
		return "", e
	}
	if email != "" {
		email, e = Normalize(email)
		if e != nil {
			return "", e
		}
		for _, v := range entries {
			if v == email {
				return email, nil
			}
		}
		return "", errors.New("Account is not registered. Run yhmcli auth setup or yhmcli auth login --account ADDRESS.")
	}
	if len(entries) == 1 {
		return entries[0], nil
	}
	if len(entries) == 0 {
		return "", errors.New("No accounts registered. Run yhmcli auth setup or yhmcli auth login --account ADDRESS.")
	}
	return "", errors.New("Multiple accounts registered. Specify --account.")
}
func Password(email string) (string, error) {
	email, e := Resolve(email)
	if e != nil {
		return "", e
	}
	return keychain.get(email)
}
func locked(fn func(string, []string) error) error {
	path, e := configDir()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(path, 0700); e != nil {
		return e
	}
	if e = directory(path); e != nil {
		return e
	}
	if e = os.Chmod(path, 0700); e != nil {
		return e
	}
	fd, e := syscall.Open(filepath.Join(path, "accounts.lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if e != nil {
		return errors.New("Cannot access account lock.")
	}
	f := os.NewFile(uintptr(fd), "accounts.lock")
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if !owned(info, false) {
		return errors.New("Account lock must be an owned regular file.")
	}
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if e = syscall.Flock(fd, syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(fd, syscall.LOCK_UN)
	entries, e := readEntries(path)
	if e != nil {
		return e
	}
	return fn(path, entries)
}
func writeEntries(path string, entries []string) error {
	sort.Strings(entries)
	f, e := os.CreateTemp(path, "accounts-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if e = json.NewEncoder(f).Encode(entries); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), filepath.Join(path, "accounts.json"))
}
func Save(email, secret string) error {
	email, e := Normalize(email)
	if e != nil {
		return e
	}
	if secret == "" || !utf8.ValidString(secret) {
		return errors.New("App password must be nonempty valid UTF-8 without control characters.")
	}
	for _, r := range secret {
		if r < 32 || r == 127 {
			return errors.New("App password must contain no control characters.")
		}
	}
	return locked(func(path string, entries []string) error {
		for _, v := range entries {
			if v == email {
				return errors.New("Account already registered. Run yhmcli auth logout --account ADDRESS before adding it again.")
			}
		}
		if e := keychain.add(email, secret); e != nil {
			return e
		}
		if e := writeIndex(path, append(entries, email)); e != nil {
			if e = keychain.delete(email); e != nil {
				return errors.New("Index update and credential rollback failed. Run yhmcli auth logout --account ADDRESS to clean up the orphaned Keychain item.")
			}
			return errors.New("Account index could not be saved. The new credential was removed.")
		}
		return nil
	})
}
func Forget(email string) error {
	email, e := Normalize(email)
	if e != nil {
		return e
	}
	return locked(func(path string, entries []string) error {
		if e := keychain.delete(email); e != nil {
			return e
		}
		out := []string{}
		for _, v := range entries {
			if v != email {
				out = append(out, v)
			}
		}
		if e := writeIndex(path, out); e != nil {
			return errors.New("Credential removed, but account index update failed. Retry yhmcli auth logout --account ADDRESS.")
		}
		return nil
	})
}
func status(code int32) error {
	switch code {
	case 0:
		return nil
	case -25300:
		return errors.New("No saved Keychain credential. Run yhmcli auth setup or yhmcli auth login --account ADDRESS.")
	case -25299:
		return errors.New("A Keychain credential already exists. Run yhmcli auth logout --account ADDRESS before adding it again.")
	case -25308, -25293:
		return errors.New("Keychain access is unavailable or denied. Unlock your login Keychain and retry.")
	case -128:
		return errors.New("Keychain access was canceled.")
	default:
		return fmt.Errorf("Keychain operation failed (status %d).", code)
	}
}
