package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRedactsCredentials(t *testing.T) {
	account := login{user: "shop", password: "p@ss/word"}
	cause := fmt.Errorf(`1045: Access denied for user 'shop'@'10.0.0.1' (mysql://shop:p%%40ss%%2Fword@db), role "shop", p@ss/word, shop_items: %w`, context.Canceled)

	err := account.redact(cause)

	want := `1045: Access denied for user '[redacted]'@'10.0.0.1' (mysql://shop:[redacted]@db), role "[redacted]", [redacted], shop_items: context canceled`
	if err.Error() != want {
		t.Errorf("got  %s\nwant %s", err, want)
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("the cause can't be recognised any more")
	}
	if errors.Unwrap(err) != nil {
		t.Error("the unredacted cause is reachable")
	}
	if text := fmt.Sprintf("%+v %#v", err, err.Error()); strings.Contains(text, "p@ss") {
		t.Errorf("the password shows up in %s", text)
	}
}

func TestSkipsStructureOfTablesWithoutRows(t *testing.T) {
	dumps := mysqlDumpArguments("shop", Tables{Excluded: []string{"cache"}, StructureOnly: []string{"logs"}})

	if len(dumps) != 2 {
		t.Fatalf("got %d dumps", len(dumps))
	}
	if rows := strings.Join(dumps[1], " "); !strings.HasSuffix(rows, "--ignore-table=shop.cache --ignore-table=shop.logs -- shop") {
		t.Errorf("unexpected arguments: %s", rows)
	}
	if structure := strings.Join(dumps[0], " "); !strings.HasSuffix(structure, "--no-data --no-tablespaces -- shop logs") {
		t.Errorf("unexpected arguments: %s", structure)
	}
}
