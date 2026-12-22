package sqlite

import (
	"path/filepath"
	"testing"
)

func TestAPINames(t *testing.T) {
	src := []byte(`#define SQLITE_NULL     5
# define SQLITE_BLOB 4
typedef struct sqlite3_value sqlite3_value;
typedef void (*sqlite3_destructor_type)(void*);
SQLITE_API const unsigned char *sqlite3_value_text(sqlite3_value*);
SQLITE_API int sqlite3_value_bytes(sqlite3_value*);
`)
	got := apiNames(src)
	for _, want := range []string{"SQLITE_NULL", "SQLITE_BLOB", "sqlite3_value", "sqlite3_value_text", "sqlite3_value_bytes"} {
		if !got[want] {
			t.Errorf("missing %s (got %v)", want, got)
		}
	}
	dir := t.TempDir()
	if n, err := APINames(dir); err != nil || len(n) != 0 {
		t.Fatalf("no header: %v %v", n, err)
	}
	writeFile(t, filepath.Join(dir, "src", "sqlite.h.in"), string(src))
	if n, err := APINames(dir); err != nil || !n["SQLITE_NULL"] {
		t.Fatalf("header: %v %v", n, err)
	}
}
