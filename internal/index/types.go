package index

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

type Lang string

const LangC Lang = "c"

type File struct {
	Path  string
	Lang  Lang
	Hash  string
	Bytes int
	Lines int
}

type SymbolKind string

const (
	KindFunc    SymbolKind = "func"
	KindProto   SymbolKind = "proto"
	KindMacro   SymbolKind = "macro"
	KindStruct  SymbolKind = "struct"
	KindTypedef SymbolKind = "typedef"
	KindGlobal  SymbolKind = "global"
)

type SymbolID string

func NewSymbolID(file string, kind SymbolKind, name string, nameOffset int) SymbolID {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d", file, kind, name, nameOffset)))
	return SymbolID(hex.EncodeToString(sum[:8]))
}

type Symbol struct {
	ID         SymbolID
	Name       string
	Kind       SymbolKind
	File       string
	StartLine  int
	EndLine    int
	NameOffset int
	Static     bool
	Extern     bool
	Signature  string
	Guards     []string
}

type RefKind string

const (
	RefCall  RefKind = "call"
	RefMacro RefKind = "macro"
	RefType  RefKind = "type"
	RefIdent RefKind = "ident"
)

type Ref struct {
	From   SymbolID
	ToName string
	Kind   RefKind
	File   string
	Line   int
	Local  bool
}

type Edge struct {
	From SymbolID
	To   SymbolID
	Kind RefKind
}

type Problem struct {
	Path    string
	Message string
}
