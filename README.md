# dedupimport

Command dedupimport finds and removes duplicate imports in a Go source file.

The command can be installed using "go install".

```
go install github.com/nishanths/dedupimport@latest
```

Documentation: <https://pkg.go.dev/github.com/nishanths/dedupimport>

## Example

Given the following file and the default flags

```
package a

import (
	"example.org/code/backend"
	be "example.org/code/backend"
)

var client backend.Client
var server be.Server

func send(req be.Request) {}
```

the result is

```
package a

import (
	"example.org/code/backend"
)

var client backend.Client
var server backend.Server

func send(req backend.Request) {}
```
