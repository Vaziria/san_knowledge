package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wargasipil/hai-tukang/internal/accounts"
)

type fakeAdmins struct {
	name, phone, password string
	calls                 int
	err                   error
}

func (f *fakeAdmins) CreateAdmin(_ context.Context, name, phone, password string) (accounts.Account, error) {
	f.calls++
	f.name, f.phone, f.password = name, phone, password
	return accounts.Account{ID: 9, Role: accounts.RoleAdmin, FullName: name, Phone: "+6281299990000"}, f.err
}

func TestAdminCreateAsksForThePasswordTwice(t *testing.T) {
	f := &fakeAdmins{}
	var out bytes.Buffer
	// Windows line ends, as a pipe there gives them.
	err := createAdmin(context.Background(), f, "Pemilik", "081299990000",
		strings.NewReader("admin-password-1\r\nadmin-password-1\r\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if f.name != "Pemilik" || f.phone != "081299990000" || f.password != "admin-password-1" {
		t.Fatalf("CreateAdmin(%q, %q, %q), want the flags and the password without line ends", f.name, f.phone, f.password)
	}
	if !strings.Contains(out.String(), "+6281299990000") {
		t.Fatalf("output %q, want the admin's number", out.String())
	}
}

func TestAdminCreateRefusesPasswordsThatDiffer(t *testing.T) {
	f := &fakeAdmins{}
	err := createAdmin(context.Background(), f, "Pemilik", "081299990000",
		strings.NewReader("admin-password-1\nadmin-password-2\n"), &bytes.Buffer{})
	if err == nil || f.calls != 0 {
		t.Fatalf("error = %v, calls = %d; want an error and no admin made", err, f.calls)
	}
}

func TestAdminCreateNeedsNameAndPhone(t *testing.T) {
	for _, np := range [][2]string{{"Pemilik", " "}, {"", "081299990000"}} {
		f := &fakeAdmins{}
		err := createAdmin(context.Background(), f, np[0], np[1], strings.NewReader("admin-password-1\nadmin-password-1\n"), &bytes.Buffer{})
		if err == nil || f.calls != 0 {
			t.Fatalf("createAdmin(%q, %q) error = %v, calls = %d; want an error and no admin made", np[0], np[1], err, f.calls)
		}
	}
}

func TestAdminCreateReportsTheServiceError(t *testing.T) {
	f := &fakeAdmins{err: accounts.ErrWeakPassword}
	err := createAdmin(context.Background(), f, "Pemilik", "081299990000",
		strings.NewReader("short\nshort\n"), &bytes.Buffer{})
	if !errors.Is(err, accounts.ErrWeakPassword) {
		t.Fatalf("error = %v, want ErrWeakPassword", err)
	}
}
