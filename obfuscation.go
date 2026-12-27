package easybackups

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/factory"

	"github.com/jonaaix/laravel-go-easy-backups/internal/database"
)

type Row map[string]string

type Obfuscator func(faker *factory.Faker, row Row) any

var obfuscatedColumn = regexp.MustCompile(`^[A-Za-z0-9_]+\.[A-Za-z0-9_]+$`)

func (b *Backup) Obfuscate(column string, replace Obfuscator) *Backup {
	if b.obfuscators == nil {
		b.obfuscators = map[string]Obfuscator{}
	}
	b.obfuscators[column] = replace

	return b
}

func (r backupRun) validateObfuscation() error {
	if len(r.obfuscators) > 0 && len(r.Databases) == 0 {
		return errors.New("only a database backup can be obfuscated")
	}
	for _, key := range r.obfuscatedColumns() {
		if !obfuscatedColumn.MatchString(key) {
			return fmt.Errorf("%q can't be obfuscated; name the column as table.column", key)
		}
		if r.obfuscators[key] == nil {
			return fmt.Errorf("%q can't be obfuscated without a function", key)
		}
		table, _, _ := strings.Cut(key, ".")
		if slices.Contains(r.ExcludeTables, table) || slices.Contains(r.ExcludeTableData, table) {
			return fmt.Errorf("the table %q can't be obfuscated and left out at the same time", table)
		}
	}

	return nil
}

func (r backupRun) obfuscatedColumns() []string {
	return slices.Sorted(maps.Keys(r.obfuscators))
}

func (r backupRun) replacements() database.Replacements {
	faker := &factory.Faker{}
	replacements := database.Replacements{}
	for key, replace := range r.obfuscators {
		table, column, _ := strings.Cut(key, ".")
		if replacements[table] == nil {
			replacements[table] = map[string]database.Replace{}
		}
		replacements[table][column] = func(row map[string]string) any { return replace(faker, row) }
	}

	return replacements
}
