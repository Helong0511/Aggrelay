package versioncheck

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"aggrelay/internal/coreversion"
)

func TestCheckOK(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT count\(\*\) FROM schema_migrations`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(28))
	for _, v := range []string{"0026_a", "0027_b"} {
		mock.ExpectQuery(`SELECT 1 FROM schema_migrations WHERE version`).
			WithArgs(v).
			WillReturnRows(sqlmock.NewRows([]string{"one"}).AddRow(1))
	}

	report, err := Check(context.Background(), db, []string{"0026_a", "0027_b"})
	if err != nil {
		t.Fatal(err)
	}
	if report.CoreVersion != coreversion.Core || report.AppliedCount != 28 {
		t.Fatalf("%+v", report)
	}
}

func TestCheckMissing(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT count\(\*\) FROM schema_migrations`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT 1 FROM schema_migrations WHERE version`).
		WithArgs("0029_x").
		WillReturnRows(sqlmock.NewRows([]string{"one"}))

	_, err = Check(context.Background(), db, []string{"0029_x"})
	if err == nil {
		t.Fatal("expected missing migration error")
	}
}
