package repository

import (
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestGroupIPRotationEntityMapping(t *testing.T) {
	policy := domain.GroupIPRotation{Enabled: true, IntervalMinutes: 7, Strategy: "least_used"}
	got := groupEntityToService(&dbent.Group{ID: 10, IPRotation: policy})
	require.Equal(t, policy, got.IPRotation)
}
