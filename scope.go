// Based on code from package go/types in the standard Go library.
// See LICENSE file for details.

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
)

// https://go.dev/ref/spec#Blocks
// https://go.dev/ref/spec#Declarations_and_scope
//
// The numbers in the line comments in the collect* functions
// correspond to the list items in the "Declarations and scope"
// section of the Go spec as of go1.26.
//
// The collect* functions do not detect invalid code (e.g.
// redeclaration of identifier in a block).
//
// The program does not construct objects for labels. These are
// not of use for the program since labels do not conflict with
// non-label identifiers. (Go spec: "In contrast to other
// identifiers, labels are not block scoped and do not conflict
// with identifiers that are not labels.")

func computeScopes(file *ast.File) map[ast.Node]*span {
	enclosingSpans := make(map[ast.Node]*span)

	po, fo := collectObjectsTop(file)
	pkgSpan := &span{
		parent:  nil,
		start:   token.NoPos,
		end:     token.NoPos,
		objects: po,
		debug:   "package",
	}
	fileSpan := &span{
		parent:  pkgSpan,
		start:   file.Pos(),
		end:     file.End(),
		objects: fo,
		debug:   "file",
	}

	enclosingSpans[file] = fileSpan
	maps.Copy(enclosingSpans, collectObjectsNonTop(file, fileSpan))

	return enclosingSpans
}

// translateNodeToSpan returns the innermost enclosing span of
// the given node n.
// The node arguments specify a current node and traversal
// stack, as available in ast.PreorderStack.
func translateNodeToSpan(n ast.Node, stack []ast.Node, enclosingSpans map[ast.Node]*span) *span {
	if s, ok := enclosingSpans[n]; ok {
		return s
	}
	for i := len(stack) - 1; i >= 0; i-- {
		if s, ok := enclosingSpans[stack[i]]; ok {
			return s
		}
	}
	return nil
}

// An object represents an entity in a declaration.
// (Go spec: "A declaration binds a non-blank identifier to a
// constant, type, type parameter, variable, function, label, or package."
// Thus an object represents one of the listed entities.)
//
// The extent defined by the scopeStart and scopeEnd fields is
// the scope of the declared identifier. (Go spec: "The scope of
// a declared identifier the extent of source text in which the
// identifier denotes the specified constant, type, variable,
// function, label, or package.")
type object struct {
	name       string    // identifier name
	isPkgName  bool      // whether the object represents an imported package
	scopeStart token.Pos // scope start position
	scopeEnd   token.Pos // scope end position
}

// A span represents an extent of source text.
// The scope of each object in the objects field of a given span
// is contained entirely within the extent of the span.
// Spans are hierarchical; the hierarchy is used during lookups
// of identifiers.
type span struct {
	parent  *span     // innermost span that encloses this span; nil if there is none
	start   token.Pos // extent start position
	end     token.Pos // extent end position
	objects []object
	debug   string
}

// lookup finds the object (if any) with the specified name in
// the span. An object is considered only if its scope starts
// either at or before the position specified by the before argument.
func (s *span) lookup(name string, before token.Pos) (object, bool) {
	if s == nil {
		panic("nil span")
	}
	for _, obj := range s.objects {
		if obj.name == name && obj.scopeStart <= before {
			return obj, true
		}
	}
	return object{}, false
}

func (s *span) lookupChain(name string, before token.Pos) (object, bool) {
	if s == nil {
		panic("nil span")
	}
	for ; s != nil; s = s.parent {
		if obj, ok := s.lookup(name, before); ok {
			return obj, ok
		}
	}
	return object{}, false
}

// collects objects whose scope is either the package block or the file block
func collectObjectsTop(file *ast.File) ([]object, []object) {
	var p, f []object

	addPkgObject := func(name string) {
		if name != "_" {
			p = append(p, object{name, false, token.NoPos, token.NoPos})
		}
	}

	addFileObject := func(name string, isPkgName bool) {
		if name != "_" {
			f = append(f, object{name, isPkgName, file.Pos(), file.End()})
		}
	}

	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.GenDecl:
			switch decl.Tok {
			case token.CONST, token.VAR:
				for _, spec := range decl.Specs {
					for _, name := range spec.(*ast.ValueSpec).Names {
						addPkgObject(name.Name) // 2
					}
				}
			case token.TYPE:
				for _, spec := range decl.Specs {
					addPkgObject(spec.(*ast.TypeSpec).Name.Name) // 2
				}
			case token.IMPORT:
				for _, spec := range decl.Specs {
					name, ok := pkgNameOfImport(spec.(*ast.ImportSpec))
					if ok {
						addFileObject(name, true) // 3
					}
				}
			}
		case *ast.FuncDecl:
			// Go spec: "the identifier init ... does not
			// introduce a new binding."
			if decl.Recv == nil && decl.Name.Name != "init" {
				addPkgObject(decl.Name.Name) // 2
			}
		}
	}

	return p, f
}

func collectObjectsNonTop(file *ast.File, fileSpan *span) map[ast.Node]*span {
	var (
		current           = fileSpan                       // the current span; initial value is the input file's span.
		handledBlockStmts = make(map[*ast.BlockStmt]*span) // block statements already handled as part of a function
		// node -> innermost span that encloses the node.
		// not all nodes will have entries in the map.
		enclosingSpans = make(map[ast.Node]*span)
	)

	// helper functions

	// adds an object with the specified name and scope positions to the current span
	add := func(name string, scopeStart, scopeEnd token.Pos) {
		if name == "_" {
			return
		}
		assert(scopeStart >= current.start)
		assert(scopeEnd <= current.end)
		current.objects = append(current.objects, object{name, false, scopeStart, scopeEnd})
	}

	associate := func(node ast.Node, s *span) {
		assert(s.start <= node.Pos())
		assert(s.end >= node.End())
		if existing, ok := enclosingSpans[node]; ok {
			panic(fmt.Sprintf("exists: node = %+v, span = %+v", node, existing))
		}
		enclosingSpans[node] = s
	}

	// handles type parameters of a function
	addFuncTParams := func(fd *ast.FuncDecl) {
		if fd.Type.TypeParams != nil {
			var end token.Pos
			if fd.Body != nil {
				end = fd.Body.End()
			} else {
				end = fd.Type.End()
			}

			for _, f := range fd.Type.TypeParams.List {
				for _, name := range f.Names {
					add(name.Name, fd.Name.End(), end) // 5
				}
			}
		}
	}

	// handles parameters and result variables of a function
	addFuncParams := func(ft *ast.FuncType, body *ast.BlockStmt) {
		if body != nil && ft.Params != nil {
			for _, f := range ft.Params.List {
				for _, name := range f.Names {
					add(name.Name, body.Pos(), body.End()) // 4
				}
			}
		}
		if body != nil && ft.Results != nil {
			for _, f := range ft.Results.List {
				for _, name := range f.Names {
					add(name.Name, body.Pos(), body.End()) // 4
				}
			}
		}
	}

	// handles receiver of a function
	addFuncReceiver := func(fd *ast.FuncDecl) {
		if fd.Body != nil && fd.Recv != nil {
			for _, f := range fd.Recv.List {
				for _, name := range f.Names {
					add(name.Name, fd.Body.Pos(), fd.Body.End()) // 4
				}
				// TODO: Handle f.Type. This corresponds to list item 5
				// (type parameter declared by a method receiver).
			}
		}
	}

	// handles type parameters of a type
	addTypeTParams := func(node *ast.TypeSpec) {
		if node.TypeParams != nil {
			for _, f := range node.TypeParams.List {
				for _, name := range f.Names {
					add(name.Name, node.Name.End(), node.End()) // 6
				}
			}
		}
	}

	// walk AST, collect objects, determine their scopes

	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		// whether at top level (i.e. outside any function)
		topLevel := func() bool {
			for _, n := range stack {
				switch n.(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					return false
				}
			}
			return true
		}()

		if topLevel {
			current = fileSpan
		}

		switch node := node.(type) {
		case *ast.BlockStmt:
			assert(!topLevel)
			if s, ok := handledBlockStmts[node]; ok {
				current = s
			} else {
				s := &span{parent: current, start: node.Pos(), end: node.End(), debug: "block"}
				current = s
				associate(node, s)
			}

		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.CaseClause, *ast.CommClause:
			assert(!topLevel)
			s := &span{parent: current, start: node.Pos(), end: node.End(), debug: "statement or clause"}
			current = s
			associate(node, s)

		case *ast.FuncDecl:
			assert(topLevel)
			orig := current
			// Note: node.Name must not be handled here.

			// create span for type parameters
			s1 := &span{parent: current, start: node.Pos(), end: node.End(), debug: "funcdecl"}
			current = s1
			associate(node, s1)
			addFuncTParams(node)

			if node.Body != nil {
				s2 := &span{parent: current, start: node.Body.Pos(), end: node.Body.End(), debug: "funcdecl/body"}
				current = s2
				associate(node.Body, s2)
				handledBlockStmts[node.Body] = s2

				addFuncParams(node.Type, node.Body)
				addFuncReceiver(node)
			}

			current = orig

		case *ast.FuncLit:
			if node.Body != nil {
				orig := current

				s := &span{parent: current, start: node.Body.Pos(), end: node.Body.End(), debug: "funclit/body"}
				current = s
				associate(node.Body, s)
				handledBlockStmts[node.Body] = s

				addFuncParams(node.Type, node.Body)

				current = orig
			}

		case *ast.TypeSpec:
			orig := current

			// create span for type parameters
			s := &span{parent: current, start: node.Pos(), end: node.End(), debug: "typespec"}
			current = s
			associate(node, s)
			addTypeTParams(node)

			current = orig
			if !topLevel {
				add(node.Name.Name, node.Name.Pos(), current.end) // 8
			}

		case *ast.ValueSpec:
			if !topLevel {
				for _, name := range node.Names {
					add(name.Name, node.End(), current.end) // 7
				}
			}

		case *ast.AssignStmt:
			assert(!topLevel)
			// i.e. ShortVarDecl in the Go spec.
			if node.Tok == token.DEFINE {
				for _, e := range node.Lhs {
					if name, ok := e.(*ast.Ident); ok {
						add(name.Name, node.End(), current.end) // 7
					}
				}
			}

		default:
			// nothing
		}

		return true
	})

	return enclosingSpans
}
