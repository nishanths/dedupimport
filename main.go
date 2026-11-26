// The command's interface is based on gofmt.
// See LICENSE file for details.

package main

import (
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nishanths/dedupimport/internal/diff"
)

type keepStrategy string

const (
	keepFirst   keepStrategy = "first"
	keepComment keepStrategy = "comment"
	keepNamed   keepStrategy = "named"
	keepUnnamed keepStrategy = "unnamed"
)

var allKeepValues = []string{
	string(keepFirst),
	string(keepComment),
	string(keepNamed),
	string(keepUnnamed),
}

func (f *keepStrategy) String() string {
	if f == nil {
		return ""
	}
	return string(*f)
}

func (f *keepStrategy) Set(arg string) error {
	switch v := keepStrategy(arg); v {
	case keepFirst, keepComment, keepNamed, keepUnnamed:
		*f = v
	default:
		return fmt.Errorf("invalid argument: %s", arg)
	}
	return nil
}

type mapFlag struct{ m map[string]string }

func (f *mapFlag) String() string {
	if f == nil {
		return fmt.Sprint((map[string]string)(nil))
	}
	return fmt.Sprint(f.m)
}

func (f *mapFlag) Set(arg string) error {
	k, v, found := strings.Cut(arg, "=")
	if !found || k == "" || v == "" {
		return fmt.Errorf("malformed argument: %s", arg)
	}
	if f.m == nil {
		f.m = make(map[string]string)
	}
	f.m[k] = v
	return nil
}

var exitStatus = 0

func setExitStatus(s int) {
	exitStatus = s
}

func usage() {
	fmt.Fprintf(os.Stderr, "usage: dedupimport [flags] [path ...]\n")
	flag.PrintDefaults()
}

var (
	doDiff         = flag.Bool("d", false, "display diffs instead of rewriting files")
	allErrors      = flag.Bool("e", false, "report all parse errors (not just the first 10 on different lines)")
	list           = flag.Bool("l", false, "list files that contain duplicate imports")
	overwrite      = flag.Bool("w", false, "write result to (source) file instead of stdout")
	importsOnly    = flag.Bool("i", false, "only modify imports; do not adjust rest of the file")
	keep           = keepUnnamed
	manualPkgNames mapFlag
)

func main() {
	flag.Var(&keep, "keep", fmt.Sprintf("specify which import to keep: %s", strings.Join(allKeepValues, ", ")))
	flag.Var(&manualPkgNames, "m", "specify package name for import path in format 'path=name'; flag may be repeated")

	flag.Usage = func() {
		usage()
		os.Exit(2)
	}
	flag.Parse()

	if flag.NArg() == 0 {
		if *overwrite {
			fmt.Fprintln(os.Stderr, "error: cannot use -w with standard input")
			os.Exit(2)
		}
		handleFile(true, "<standard input>", os.Stdout, os.Stderr)
	} else {
		for i := 0; i < flag.NArg(); i++ {
			path := flag.Arg(i)
			info, err := os.Stat(path)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				setExitStatus(1)
			} else if info.IsDir() {
				handleDir(path)
			} else {
				handleFile(false, path, os.Stdout, os.Stderr)
			}
		}
	}

	os.Exit(exitStatus)
}

type importInfo struct {
	spec  *ast.ImportSpec
	keep  bool
	super *ast.ImportSpec // superseded by this spec
}

type importDesc struct {
	name string        // package name of imported package; non-empty
	path *ast.BasicLit // import path
}

type multierror struct{ messages []string }

func (e *multierror) Error() string {
	var buf strings.Builder
	for i, s := range e.messages {
		buf.WriteString(s)
		if i != len(e.messages)-1 {
			buf.WriteByte('\n')
		}
	}
	return buf.String()
}

func parserMode() parser.Mode {
	mode := parser.SkipObjectResolution | parser.ParseComments
	if *allErrors {
		mode |= parser.AllErrors
	}
	return mode
}

func processFile(fset *token.FileSet, src []byte, filename string) (*ast.File, error) {
	file, err := parser.ParseFile(fset, filename, src, parserMode())
	if err != nil {
		return nil, err
	}

	dels, err := computeImports(file.Imports)
	if err != nil {
		return nil, err
	}
	if len(dels) == 0 {
		return nil, nil // nothing to do
	}

	if !*importsOnly {
		changes, err := computePkgNameChanges(fset, dels)
		if err != nil {
			return nil, err
		}
		if _, err := updateQualifiedIdents(fset, file, changes); err != nil {
			return nil, err
		}
	}
	updateImports(fset, file, dels)

	return file, nil
}

func computeImports(orig []*ast.ImportSpec) (dels []importInfo, _ error) {
	var (
		order  = make(map[*ast.ImportSpec]int)
		byPath = make(map[string][]*ast.ImportSpec)
	)

	for idx, spec := range orig {
		path := importPathString(spec)
		order[spec] = idx
		byPath[path] = append(byPath[path], spec)
	}

	for _, specs := range byPath {
		if len(specs) <= 1 {
			continue
		}

		var keepIdx int

		switch keep {
		case keepFirst:
			keepIdx = 0
		case keepComment:
			keepIdx = 0
			for i, spec := range specs {
				if spec.Comment != nil || spec.Doc != nil {
					keepIdx = i
				}
			}
		case keepNamed:
			keepIdx = 0
			shortestLen := -1
			for i, spec := range specs {
				if spec.Name != nil {
					if shortestLen == -1 || len(spec.Name.Name) < shortestLen {
						shortestLen = len(spec.Name.Name)
						keepIdx = i
					}
				}
			}
		case keepUnnamed:
			keepIdx = 0
			for i, spec := range specs {
				if spec.Name == nil {
					keepIdx = i
					break
				}
			}
		}

		for i := range specs {
			if i == keepIdx {
				continue
			}
			if specs[i].Name != nil && (specs[i].Name.Name == "." || specs[i].Name.Name == "_") {
				continue
			}
			dels = append(dels, importInfo{
				spec:  specs[i],
				keep:  false,
				super: specs[keepIdx],
			})
		}
	}

	slices.SortFunc(dels, func(a, b importInfo) int {
		return cmp.Compare(order[a.spec], order[b.spec])
	})
	return dels, nil
}

func computePkgNameChanges(fset *token.FileSet, dels []importInfo) (map[string]importDesc, error) {
	pkgNameError := func(spec *ast.ImportSpec) string {
		return fmt.Sprintf("%s: cannot determine package name of import %s",
			fset.Position(spec.Pos()),
			spec.Path.Value)
	}

	changes := make(map[string]importDesc)
	var errors []string

	for _, info := range dels {
		old, ok1 := pkgNameOfImport(info.spec)
		if !ok1 {
			errors = append(errors, pkgNameError(info.spec))
		}
		new, ok2 := pkgNameOfImport(info.super)
		if !ok2 {
			errors = append(errors, pkgNameError(info.super))
		}
		if !ok1 || !ok2 {
			continue
		}
		changes[old] = importDesc{new, info.super.Path}
	}

	if len(errors) > 0 {
		return nil, &multierror{errors}
	}
	return changes, nil
}

func updateImports(fset *token.FileSet, file *ast.File, dels []importInfo) {
	// convert input slice into a set for lookup
	deletes := make(map[*ast.ImportSpec]struct{})
	for _, info := range dels {
		deletes[info.spec] = struct{}{}
	}

	deleteImports(fset, file, func(spec *ast.ImportSpec) bool {
		_, ok := deletes[spec]
		return ok
	})
}

func updateQualifiedIdents(fset *token.FileSet, file *ast.File, changes map[string]importDesc) (changed bool, err error) {
	enclosingSpans := computeScopes(file)
	var errors []string

	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			span := translateNodeToSpan(n, stack, enclosingSpans)

			// https://go.dev/ref/spec#Qualified_identifiers
			x, ok := n.X.(*ast.Ident)
			if !ok {
				break // cannot be a qualified identifier (prefix is not an identifier)
			}

			if obj, found := span.lookupChain(x.Name, n.Pos()); !found || !obj.isPkgName {
				break // not a qualified identifier (prefix does not denote an imported package)
			}

			to, ok := changes[x.Name]
			if !ok {
				break
			}

			if obj, found := span.lookupChain(to.name, n.Pos()); !found || obj.isPkgName {
				// do the rewrite
				x.Name = to.name
				changed = true
			} else {
				n2 := *n
				x2 := *n.X.(*ast.Ident)
				x2.Name = to.name
				n2.X = &x2
				e := fmt.Sprintf("%s: cannot rewrite %s -> %s: identifier %s does not denote package of import %s",
					fset.Position(n.Pos()),
					formatNode(fset, n), formatNode(fset, &n2),
					to.name, to.path.Value)
				errors = append(errors, e)
			}
		}
		return true
	})

	if len(errors) > 0 {
		return changed, &multierror{errors}
	}
	return changed, nil
}

func pkgNameOfImport(spec *ast.ImportSpec) (string, bool) {
	if spec.Name != nil {
		if name := spec.Name.Name; name != "_" && name != "." {
			return name, true
		}
	}
	path := importPathString(spec)
	if name, ok := manualPkgNames.m[path]; ok {
		return name, true
	}
	// guess package name from import path string
	if name := guessPkgName(path); isValidIdentifier(name) {
		return name, true
	}
	return "", false
}

var (
	modulevn = regexp.MustCompile(`^v\d+$`)
	dotvn    = regexp.MustCompile(`\.v\d+$`)
)

func guessPkgName(importPath string) string {
	base := path.Base(importPath)

	switch {
	case modulevn.MatchString(base):
		base = path.Base(path.Dir(importPath))
	case dotvn.MatchString(base):
		base = dotvn.ReplaceAllString(base, "")
	}

	base = strings.TrimPrefix(base, "go-")
	base = strings.TrimSuffix(base, "-go")
	return base
}

func handleFile(stdin bool, filename string, wout, werr io.Writer) {
	var src []byte
	var err error

	if stdin {
		src, err = io.ReadAll(os.Stdin)
	} else {
		src, err = os.ReadFile(filename)
	}
	if err != nil {
		fmt.Fprintln(werr, err)
		setExitStatus(1)
		return
	}

	fset := token.NewFileSet()

	changedFile, err := processFile(fset, src, filename)
	if err != nil {
		scanner.PrintError(werr, err)
		setExitStatus(1)
		return
	}

	res := src
	if changedFile != nil {
		var buf bytes.Buffer
		if err := format.Node(&buf, fset, changedFile); err != nil {
			fmt.Fprintln(werr, err)
			setExitStatus(1)
			return
		}
		res = buf.Bytes()
	}

	if err := writeOutput(wout, src, res, filename); err != nil {
		fmt.Fprintln(werr, err)
		setExitStatus(1)
	}
}

func handleDir(p string) {
	if err := filepath.Walk(p, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !isGoFile(info) {
			return nil
		}
		handleFile(false, path, os.Stdout, os.Stderr)
		return nil
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		setExitStatus(1)
	}
}

func writeOutput(out io.Writer, src, res []byte, filename string) error {
	// The logic was copied from processFile in cmd/gofmt.
	// See LICENSE file for details.

	if !bytes.Equal(res, src) {
		if *list {
			fmt.Fprintln(out, filename)
		}
		if *overwrite {
			fi, err := os.Stat(filename)
			if err != nil {
				return err
			}
			perm := fi.Mode().Perm()
			// make a temporary backup before overwriting original
			bakname, err := backupFile(filename+".", src, perm)
			if err != nil {
				return err
			}
			err = os.WriteFile(filename, res, perm)
			if err != nil {
				os.Rename(bakname, filename)
				return err
			}
			err = os.Remove(bakname)
			if err != nil {
				return err
			}
		}
		if *doDiff {
			newName := filepath.ToSlash(filename)
			oldName := newName + ".orig"
			out.Write(diff.Diff(oldName, src, newName, res))
		}
	}

	if !*list && !*overwrite && !*doDiff {
		if _, err := out.Write(res); err != nil {
			return err
		}
	}

	return nil
}

func isGoFile(f os.FileInfo) bool {
	return !f.IsDir() && !strings.HasPrefix(f.Name(), ".") && strings.HasSuffix(f.Name(), ".go")
}

func importPathString(spec *ast.ImportSpec) string {
	s, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		panic(fmt.Sprintf("unquote import path %s: %s", spec.Path.Value, err))
	}
	return s
}

func isValidIdentifier(s string) bool {
	// spec: "An identifier is a sequence of one or more
	// letters and digits. The first character in an
	// identifier must be a letter."
	if len(s) == 0 {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if unicode.IsLetter(r) {
				continue
			}
			return false
		} else {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
			return false
		}
	}

	// spec: "keywords are reserved and may not be used as
	// identifiers."
	if isGoKeyword(s) {
		return false
	}

	return true
}

// https://go.dev/ref/spec#Keywords
var goKeywords = map[string]struct{}{
	"break":    {},
	"case":     {},
	"chan":     {},
	"const":    {},
	"continue": {},

	"default":     {},
	"defer":       {},
	"else":        {},
	"fallthrough": {},
	"for":         {},

	"func":   {},
	"go":     {},
	"goto":   {},
	"if":     {},
	"import": {},

	"interface": {},
	"map":       {},
	"package":   {},
	"range":     {},
	"return":    {},

	"select": {},
	"struct": {},
	"switch": {},
	"type":   {},
	"var":    {},
}

func isGoKeyword(w string) bool {
	_, ok := goKeywords[w]
	return ok
}

func formatNode(fset *token.FileSet, node any) string {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, node); err != nil {
		panic(err)
	}
	return buf.String()
}

func assert(v bool) {
	if !v {
		panic("assertion failed")
	}
}

// ----------------------------------------------------------------------------
// func deleteImports is based on:
// golang.org/x/tools@v0.52.0/go/astutil DeleteNamedImport.
// See LICENSE file for details.

// deleteImports deletes the *ast.ImportSpec nodes for which del
// returns true. Comments associated with deleted *ast.ImportSpec
// nodes are also deleted.
// deleteImports adjusts f.Decls, f.Imports, and f.Comments to
// match the changes.
func deleteImports(fset *token.FileSet, f *ast.File, del func(*ast.ImportSpec) bool) (deleted bool) {
	var (
		delspecs    = make(map[*ast.ImportSpec]bool)
		delcomments = make(map[*ast.CommentGroup]bool)
	)

	for i := 0; i < len(f.Decls); i++ {
		gen, ok := f.Decls[i].(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			continue
		}

		for j := 0; j < len(gen.Specs); j++ {
			impspec := gen.Specs[j].(*ast.ImportSpec)
			if !del(impspec) {
				continue
			}

			// We found an import spec to be deleted.
			// Delete it.
			delspecs[impspec] = true
			deleted = true
			gen.Specs = slices.Delete(gen.Specs, j, j+1)

			if impspec.Doc != nil {
				delcomments[impspec.Doc] = true
			}
			if impspec.Comment != nil {
				delcomments[impspec.Comment] = true
			}

			if j > 0 {
				lastImpspec := gen.Specs[j-1].(*ast.ImportSpec)
				lastLine := fset.PositionFor(lastImpspec.Path.ValuePos, false).Line
				line := fset.PositionFor(impspec.Path.ValuePos, false).Line

				// We deleted an entry but now there may be
				// a blank line-sized hole where the import was.
				if line-lastLine > 1 {
					// There was a blank line immediately preceding the deleted import,
					// so there's no need to close the hole.
					// Do nothing.
				} else if line != fset.File(gen.Rparen).LineCount() {
					// There was no blank line. Close the hole.
					fset.File(gen.Rparen).MergeLine(line)
				}
			}
			j--

			// If this was the last import spec in this decl,
			// delete the decl, too.
			if len(gen.Specs) == 0 {
				f.Decls = slices.Delete(f.Decls, i, i+1)
				i--
			}
		}
	}

	// Delete imports from f.Imports.
	before := len(f.Imports)
	f.Imports = slices.DeleteFunc(f.Imports, func(imp *ast.ImportSpec) bool {
		_, ok := delspecs[imp]
		return ok
	})
	if len(f.Imports)+len(delspecs) != before {
		// This can happen when the AST is invalid (i.e. imports differ between f.Decls and f.Imports).
		panic(fmt.Sprintf("deleted specs from Decls but not Imports: %v", delspecs))
	}

	// Delete comments from f.Comments.
	f.Comments = slices.DeleteFunc(f.Comments, func(cg *ast.CommentGroup) bool {
		_, ok := delcomments[cg]
		return ok
	})

	return
}

// ----------------------------------------------------------------------------
// Copied from cmd/gofmt.
// commit e86168430f0aab8f971763e4b00c2aae7bec55f0
// See LICENSE file for details.

const chmodSupported = runtime.GOOS != "windows"

// backupFile writes data to a new file named filename<number> with permissions perm,
// with <number> randomly chosen such that the file name is unique. backupFile returns
// the chosen file name.
func backupFile(filename string, data []byte, perm os.FileMode) (string, error) {
	// create backup file
	f, err := os.CreateTemp(filepath.Dir(filename), filepath.Base(filename))
	if err != nil {
		return "", err
	}
	bakname := f.Name()
	if chmodSupported {
		err = f.Chmod(perm)
		if err != nil {
			f.Close()
			os.Remove(bakname)
			return bakname, err
		}
	}

	// write data to backup file
	n, err := f.Write(data)
	if err == nil && n < len(data) {
		err = io.ErrShortWrite
	}
	if err1 := f.Close(); err == nil {
		err = err1
	}

	return bakname, err
}
