package main

import (
	"bytes"
	"flag"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishanths/dedupimport/internal/diff"
)

func Test(t *testing.T) {
	type testcase struct {
		filename    string
		keep        keepStrategy
		importsOnly bool
	}

	// TODO: these test files could be shorter and more focused.
	testcases := []testcase{
		// old
		{"cannot.go", keepUnnamed, false},
		{"comment.go", keepComment, false},
		{"dotimport.go", keepUnnamed, false},
		{"example.go", keepUnnamed, false},
		{"example2.go", keepUnnamed, false},
		{"first1.go", keepFirst, false},
		{"first2.go", keepFirst, false},
		{"importsonly.go", keepUnnamed, true},
		{"invalidident.go", keepUnnamed, false},
		{"misc.go", keepUnnamed, false},
		{"named.go", keepNamed, false},
		{"packagename.go", keepUnnamed, false},
		{"packagename_v2.go", keepUnnamed, false},
		{"plentyimports.go", keepUnnamed, false},
		{"removedcomments.go", keepUnnamed, false},
		{"samename.go", keepUnnamed, false},
		{"scope1.go", keepUnnamed, false},
		{"scope2.go", keepUnnamed, false},
		{"scopeafter1.go", keepUnnamed, false},
		{"scopeafter2.go", keepUnnamed, false},
		{"shortvar.go", keepUnnamed, false},
		{"space.go", keepUnnamed, false},
		{"spaceall1.go", keepUnnamed, false},
		{"spaceall2.go", keepUnnamed, false},

		{"typespec1.go", keepUnnamed, false},
		{"typespec2.go", keepUnnamed, false},
	}

	for _, tc := range testcases {
		t.Run(tc.filename, func(t *testing.T) {
			keep = tc.keep
			*importsOnly = tc.importsOnly
			testFile(t, filepath.Join("testdata", tc.filename))
		})
	}
}

func testFile(t *testing.T, path string) {
	outpath := func(p string) string { return strings.TrimSuffix(p, ".go") + ".out" }
	errpath := func(p string) string { return strings.TrimSuffix(p, ".go") + ".err" }
	data := func(b []byte, err error) []byte {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	wantout := data(os.ReadFile(outpath(path)))
	wanterr := data(os.ReadFile(errpath(path)))

	var stdout, stderr bytes.Buffer
	handleFile(false, path, &stdout, &stderr)

	if !bytes.Equal(wantout, stdout.Bytes()) {
		t.Errorf("stdout differs")
		t.Logf("%s\n", diff.Diff("want", wantout, "got", stdout.Bytes()))
	}

	if !bytes.Equal(wanterr, stderr.Bytes()) {
		t.Errorf("stderr differs")
		t.Logf("%s\n", diff.Diff("want", wanterr, "got", stderr.Bytes()))
	}
}

func TestGuessPkgName(t *testing.T) {
	type testcase struct {
		path string
		want string
	}
	testcases := []testcase{
		{"example.com/code/bar", "bar"},
		{"example.com/code/bar/v2", "bar"},
		{"example.com/code/go-bar/v2", "bar"},
		{"example.com/code/bar-go/v2", "bar"},
		{"gopkg.in/yaml.v2", "yaml"},
		{"gopkg.in/go-yaml.v2", "yaml"},
		{"gopkg.in/yaml-go.v2", "yaml"},
		{"example.com/code/go-baz", "baz"},
		{"example.com/code/quux-go", "quux"},
	}
	for _, tc := range testcases {
		got := guessPkgName(tc.path)
		if tc.want != got {
			t.Errorf("path %s: want: %s, got: %s", tc.path, tc.want, got)
		}
	}
}

func TestFlags(t *testing.T) {
	t.Run("keep", func(t *testing.T) {
		type testcase struct {
			args  []string
			want  keepStrategy
			error string
		}
		testcases := []testcase{
			{[]string{"-k", ""}, "", "invalid argument: "},
			{[]string{"-k", " "}, "", "invalid argument:  "},
			{[]string{"-k", "abc"}, "", "invalid argument: abc"},
			{[]string{"-k", " first"}, "", "invalid argument:  first"},
			{[]string{"-k", "first"}, keepFirst, ""},
			{[]string{"-k", "comment"}, keepComment, ""},
			{[]string{"-k", "named"}, keepNamed, ""},
			{[]string{"-k", "unnamed"}, keepUnnamed, ""},
		}
		for _, tc := range testcases {
			var k keepStrategy
			fs := flag.NewFlagSet(t.Name(), flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.Var(&k, "k", "")

			err := fs.Parse(tc.args)

			switch {
			case err == nil && tc.error != "":
				t.Errorf("%v: got nil error, want: %q", tc.args, tc.error)
			case err != nil && tc.error == "":
				t.Errorf("%v: got error %q, want nil", tc.args, err)
			case err != nil && !strings.HasSuffix(err.Error(), tc.error):
				t.Errorf("%v: got error %q, want %q", tc.args, err, tc.error)
			case k != tc.want:
				t.Errorf("%v: got: %v, want: %v", tc.args, k, tc.want)
			}
		}
	})

	t.Run("map", func(t *testing.T) {
		type testcase struct {
			args  []string
			want  map[string]string
			error string
		}
		testcases := []testcase{
			{[]string{"-m", ""}, nil, "malformed argument: "},
			{[]string{"-m", " "}, nil, "malformed argument:  "},
			{[]string{"-m", "="}, nil, "malformed argument: ="},
			{[]string{"-m", "word1"}, nil, "malformed argument: word1"},
			{[]string{"-m", "word1 word2"}, nil, "malformed argument: word1 word2"},
			{[]string{"-m", " =   "}, map[string]string{" ": "   "}, ""},
			{[]string{"-m", "a=x", "-m", "word1", "-m", "b=y"}, map[string]string{"a": "x"}, "malformed argument: word1"},
			{[]string{"-m", "a=x"}, map[string]string{"a": "x"}, ""},
			{[]string{
				"-m", "a=x",
				"-m", "foo/bar=quux",
				"-m", "a=y",
				"-m", " key whitespace = value whitespace ",
			}, map[string]string{
				"a":                "y",
				"foo/bar":          "quux",
				" key whitespace ": " value whitespace ",
			}, ""},
		}
		for _, tc := range testcases {
			var m mapFlag
			fs := flag.NewFlagSet(t.Name(), flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.Var(&m, "m", "")

			err := fs.Parse(tc.args)

			switch {
			case err == nil && tc.error != "":
				t.Errorf("%v: got nil error, want: %q", tc.args, tc.error)
			case err != nil && tc.error == "":
				t.Errorf("%v: got error %q, want nil", tc.args, err)
			case err != nil && !strings.HasSuffix(err.Error(), tc.error):
				t.Errorf("%v: got error %q, want %q", tc.args, err, tc.error)
			case !maps.Equal(m.m, tc.want):
				t.Errorf("%v: got: %v, want: %v", tc.args, m, tc.want)
			}
		}
	})
}
