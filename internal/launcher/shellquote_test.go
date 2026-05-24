package launcher

import "testing"

func TestShellQuote_NoSpecialChars(t *testing.T) {
	got := shellQuote("hello")
	if got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}
}

func TestShellQuote_Empty(t *testing.T) {
	got := shellQuote("")
	if got != "''" {
		t.Errorf("got %q, want %q", got, "''")
	}
}

func TestShellQuote_WithSpaces(t *testing.T) {
	got := shellQuote("/home/user/my project")
	want := "'/home/user/my project'"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestShellQuote_WithSingleQuotes(t *testing.T) {
	got := shellQuote("it's here")
	want := "'it'\"'\"'s here'"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestShellQuote_PathWithParens(t *testing.T) {
	got := shellQuote("/home/user/project (copy)")
	want := "'/home/user/project (copy)'"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestShellQuote_SimplePath(t *testing.T) {
	got := shellQuote("/home/user/project")
	if got != "/home/user/project" {
		t.Errorf("simple path should not be quoted, got %q", got)
	}
}

func TestShellQuote_Ampersand(t *testing.T) {
	got := shellQuote("foo&bar")
	want := "'foo&bar'"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
