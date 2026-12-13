package main

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestExpiryUsesDedicatedFunction(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery(`SELECT expire_group_rate_limit_429\(\)`).WillReturnRows(sqlmock.NewRows([]string{"n"}).AddRow(2))
	n, err := expire(context.Background(), db)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestExpiryReportsDatabaseFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery(`SELECT expire_group_rate_limit_429\(\)`).WillReturnError(errors.New("fixture database unavailable"))
	_, err = expire(context.Background(), db)
	require.Error(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
