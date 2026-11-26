package a

import "fmt"
import f "fmt"

type T1[f any] struct {
	y f.Formatter
	z fmt.Formatter
}

type T2[fmt any] struct {
	y f.Formatter
	z fmt.Formatter
}
