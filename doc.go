// Command dedupimport finds and removes duplicate imports in a Go source file.
//
// The program resolves duplicate imports by keeping the unnamed import and
// deleting named imports.
// This behavior can be customized with the -keep flag.
// After resolving duplicate imports, the program updates code in the rest of
// the file that may be using the package name of a deleted import to use the
// package name of the kept import.
//
// # Usage
//
// The command line usage is:
//
//	dedupimport [flags] [path ...]
//
// The path argument specifies a file or directory to be processed.
// Given a file, the command processes that file; given a directory, the command
// processes all .go files in that directory, recursively (with the exception
// that file names starting with a period are ignored).
// If no path arguments are provided, the command processes the standard input.
// The result is written to the standard output by default.
//
// For information about the flags, see "dedupimport -h".
//
// The dedupimport command exits 0 on success, and >0 if an error occurs.
//
// # Resolving duplicate imports
//
// An import declaration that specifies the same import path as another import
// declaration in a source file is considered a duplicate import. For example:
//
//	import "math/bits"
//	import b "math/bits"
//
// By default, the program resolves duplicate imports by keeping the unnamed
// import and deleting named imports.
// As special cases, the program never deletes side-effect imports ("_") and dot
// imports ("."), and these imports are not considered when computing duplicate
// imports in a source file.
//
// The -keep flag determines which import to keep (and which to delete) amongst
// the duplicate imports. The argument to the flag is one of the following
// keywords. The default argument is "unnamed".
//
//	first      Keep import that appears first in source code order.
//	comment    Keep import that has a doc or line comment.
//	named      Keep named import with shortest name.
//	unnamed    Keep unnamed import.
//
// If none of the imports in the file match the given -keep flag condition, the
// program behaves as if "-keep first" were specified. If multiple imports
// in the file match the given -keep flag condition, the first such matching
// import in source code order is kept.
//
// # Rewriting qualified identifiers
//
// After resolving duplicate imports, the program updates code in the rest of
// the file that may be using the package name of a deleted import to use the
// package name of the kept import.
// This behavior can be controlled with the -i flag.
// Specifically, the program updates package names in [qualified identifiers].
//
// In some scenarios, the program cannot rewrite a qualified identifier to use
// the updated package name. For example, given the following source file and
// assuming flag "-keep unnamed" is given, it is incorrect to rewrite
// urlpkg.Parse to url.Parse in func fetch because the identifier "url" in the
// block does not denote the package of the "net/url" import (it denotes the
// function parameter variable).
//
//	package a
//
//	import (
//		"net/url"
//		urlpkg "net/url"
//	)
//
//	var google = &url.URL{Host: "google.com"}
//
//	func fetch(url string) {
//		x, err := urlpkg.Parse(url)
//		...
//	}
//
// If the program detects a scenario that will result in an incorrect rewrite,
// the program prints an error message, skips processing of the file, and
// sets a non-zero exit status.
//
//	file.go:11:12: cannot rewrite urlpkg.Parse -> url.Parse: identifier url does not denote package of import "net/url"
//
// # Package names of imports
//
// The program determines the package name of an import from the package name in
// the import declaration (if the import is a named import), or by guessing it
// from the import path string. See below for examples.
// If the program is unable to determine the package name, the program
// prints an error message, skips processing of the file, and sets a non-zero
// exit status.
//
//	Import declaration                    Package name
//
//	import "example.com/code/bar"         bar
//	import barpkg "example.com/code/bar"  barpkg
//	import "example.com/code/bar/v2"      bar
//	import "gopkg.in/yaml.v2"             yaml
//	import "example.com/code/go-baz"      baz
//	import "example.com/code/quux-go"     quux
//
// The -m flag may be used to manually specify the package name for an import
// path. The specified package name will be used instead of guessing it
// from the import path string.
// The format of the -m flag is:
//
//	-m path=name
//
// The -m flag may be repeated. For example:
//
//	$ dedupimport -m example.org/proj/server/impl=serverimpl       \
//	              -m example.com/code/engine/v8=v8                 \
//	              -m example.com/code/kubernetes-client=kubeclient
//
// # Examples
//
// Given the default flags and the following file
//
//	package main
//
//	import "fmt"
//	import	f "fmt"
//
//	func main() {
//		fmt.Println("hello")
//		f.Println("world")
//	}
//
// the result is
//
//	package main
//
//	import "fmt"
//
//	func main() {
//		fmt.Println("hello")
//		fmt.Println("world")
//	}
//
// # Bugs
//
// The program may perform incorrect rewrites of qualified identifiers.
//
// [qualified identifiers]: https://go.dev/ref/spec#Qualifier_identifiers
package main
