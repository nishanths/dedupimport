package pkg

import (
	"example.com/foo/shellutil"
	"gopkg.in/go-git.v3"
	"google.io/meta/v1"
	"example.com/code/go-xyz"
	"example.com/code/abc-go"

	a "example.com/foo/shellutil"
	b "gopkg.in/go-git.v3"
	c "google.io/meta/v1"
	d "example.com/code/go-xyz"
	e "example.com/code/abc-go"
)

func foo() {
	_ = a.x
	_ = b.x
	{
		_ = c.x
	}
	_ = d.x
	{
		_ = e.x
	}
}
