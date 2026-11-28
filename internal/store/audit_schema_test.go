package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/brightpuddle/clara/internal/store/storedb"
)

func tableInfo(t *testing.T, s *Store, table string) string {
	t.Helper()
	rows, err := s.db.Query(
		`SELECT cid, name, type, "notnull", dflt_value, pk FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var sb strings.Builder
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt *string
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		d := "<nil>"
		if dflt != nil {
			d = *dflt
		}
		fmt.Fprintf(&sb, "%d|%s|%s|%d|%s|%d\n", cid, name, typ, notnull, d, pk)
	}
	return sb.String()
}

// TestAuditSchemaMatchesSQLC guards against drift between the runtime DDL in
// audit.go and the schema.sql that sqlc generates code from.
func TestAuditSchemaMatchesSQLC(t *testing.T) {
	runtime, err := OpenMemory(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })

	ref, err := OpenMemory(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ref.Close() })

	tables := []string{"trigger_runs", "tool_calls", "activity_samples"}
	for _, tbl := range tables {
		if _, err := ref.db.Exec("DROP TABLE " + tbl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ref.db.Exec(storedb.Schema); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range tables {
		got, want := tableInfo(t, runtime, tbl), tableInfo(t, ref, tbl)
		if got != want {
			t.Errorf("%s schema drift\nruntime:\n%s\nschema.sql:\n%s", tbl, got, want)
		}
	}
}
