// Package migrations SQL files ko binary ke andar embed karta hai, taaki container ko alag files na chahiye.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
