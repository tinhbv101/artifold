// Package db opens the SQLite database and applies the schema.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed migrate_2.sql
var migrate2 string

//go:embed migrate_3.sql
var migrate3 string

//go:embed migrate_4.sql
var migrate4 string

//go:embed migrate_5.sql
var migrate5 string

//go:embed migrate_6.sql
var migrate6 string

//go:embed migrate_7.sql
var migrate7 string

//go:embed migrate_8.sql
var migrate8 string

//go:embed migrate_9.sql
var migrate9 string

//go:embed migrate_10.sql
var migrate10 string

//go:embed migrate_11.sql
var migrate11 string

//go:embed migrate_12.sql
var migrate12 string

//go:embed migrate_13.sql
var migrate13 string

//go:embed migrate_14.sql
var migrate14 string

//go:embed migrate_15.sql
var migrate15 string

//go:embed migrate_16.sql
var migrate16 string

//go:embed migrate_17.sql
var migrate17 string

//go:embed migrate_18.sql
var migrate18 string

//go:embed migrate_19.sql
var migrate19 string

//go:embed migrate_20.sql
var migrate20 string

//go:embed migrate_21.sql
var migrate21 string

//go:embed migrate_22.sql
var migrate22 string

//go:embed migrate_23.sql
var migrate23 string

//go:embed migrate_24.sql
var migrate24 string

//go:embed migrate_25.sql
var migrate25 string

//go:embed migrate_26.sql
var migrate26 string

//go:embed migrate_27.sql
var migrate27 string

//go:embed migrate_28.sql
var migrate28 string

//go:embed migrate_29.sql
var migrate29 string

//go:embed migrate_30.sql
var migrate30 string

//go:embed migrate_31.sql
var migrate31 string

//go:embed migrate_32.sql
var migrate32 string

//go:embed migrate_33.sql
var migrate33 string

//go:embed migrate_34.sql
var migrate34 string

//go:embed migrate_35.sql
var migrate35 string

//go:embed migrate_36.sql
var migrate36 string

//go:embed migrate_37.sql
var migrate37 string

//go:embed migrate_38.sql
var migrate38 string

//go:embed migrate_39.sql
var migrate39 string

//go:embed migrate_40.sql
var migrate40 string

//go:embed migrate_41.sql
var migrate41 string

//go:embed migrate_42.sql
var migrate42 string

//go:embed migrate_43.sql
var migrate43 string

//go:embed migrate_44.sql
var migrate44 string

//go:embed migrate_45.sql
var migrate45 string

//go:embed migrate_46.sql
var migrate46 string

//go:embed migrate_47.sql
var migrate47 string

//go:embed migrate_48.sql
var migrate48 string

//go:embed migrate_49.sql
var migrate49 string

//go:embed migrate_50.sql
var migrate50 string

//go:embed migrate_51.sql
var migrate51 string

//go:embed migrate_52.sql
var migrate52 string

//go:embed migrate_53.sql
var migrate53 string

//go:embed migrate_54.sql
var migrate54 string

//go:embed migrate_55.sql
var migrate55 string

//go:embed migrate_56.sql
var migrate56 string

//go:embed migrate_57.sql
var migrate57 string

//go:embed migrate_58.sql
var migrate58 string

//go:embed migrate_59.sql
var migrate59 string

//go:embed migrate_60.sql
var migrate60 string

//go:embed migrate_61.sql
var migrate61 string

//go:embed migrate_62.sql
var migrate62 string

//go:embed migrate_63.sql
var migrate63 string

//go:embed migrate_64.sql
var migrate64 string

//go:embed migrate_65.sql
var migrate65 string

//go:embed migrate_66.sql
var migrate66 string

// migrations[i] takes the database from user_version i to i+1; schema.sql stays frozen as v1.
var migrations = []string{schema, migrate2, migrate3, migrate4, migrate5, migrate6, migrate7, migrate8, migrate9, migrate10, migrate11, migrate12, migrate13, migrate14, migrate15, migrate16, migrate17, migrate18, migrate19, migrate20, migrate21, migrate22, migrate23, migrate24, migrate25, migrate26, migrate27, migrate28, migrate29, migrate30, migrate31, migrate32, migrate33, migrate34, migrate35, migrate36, migrate37, migrate38, migrate39, migrate40, migrate41, migrate42, migrate43, migrate44, migrate45, migrate46, migrate47, migrate48, migrate49, migrate50, migrate51, migrate52, migrate53, migrate54, migrate55, migrate56, migrate57, migrate58, migrate59, migrate60, migrate61, migrate62, migrate63, migrate64, migrate65, migrate66}

var schemaVersion = len(migrations)

// Open opens the database at path, creating and migrating it when needed.
func Open(path string) (*sql.DB, error) {
	// Pragmas go in the DSN so every pooled connection gets them.
	d, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// One connection serialises writes, so a UNIQUE race surfaces as a constraint error, not SQLITE_BUSY.
	d.SetMaxOpenConns(1)
	if err := migrate(d); err != nil {
		d.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return d, nil
}

func migrate(d *sql.DB) error {
	var v int
	if err := d.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v >= schemaVersion {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range migrations[v:] {
		if _, err := tx.Exec(m); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}
