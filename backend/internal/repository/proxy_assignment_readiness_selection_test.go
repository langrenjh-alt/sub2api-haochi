package repository

import (
	"context"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestProxyReadinessSelectionSQLAlwaysFiltersLocalState(t *testing.T) {
	for _, mode := range []string{"random", "least_used"} {
		t.Run(mode, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			repo := newProxyRepositoryWithSQL(client, db)
			mock.ExpectBegin()
			tx, err := client.Tx(context.Background())
			require.NoError(t, err)
			if mode == "least_used" {
				mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			// A regression removing the readiness predicate fails this expectation even
			// when no external PostgreSQL integration-test DSN is available.
			mock.ExpectQuery(`p\.kind<>'local_ipv6' OR p\.readiness_status IN \('','ready'\)`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
			selected, err := repo.SelectAccountProxy(dbent.NewTxContext(context.Background(), tx), mode)
			require.NoError(t, err)
			require.Zero(t, selected)
			mock.ExpectRollback()
			require.NoError(t, tx.Rollback())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
