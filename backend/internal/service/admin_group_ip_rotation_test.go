//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestGroupIPRotationCreateDefaultsAndValidation(t *testing.T) {
	ctx := context.Background()
	repo := &groupRepoStubForAdmin{}
	svc := &adminServiceImpl{groupRepo: repo}
	_, err := svc.CreateGroup(ctx, &CreateGroupInput{Name: "g", Platform: PlatformOpenAI, RateMultiplier: 1})
	require.NoError(t, err)
	require.Equal(t, domain.DefaultGroupIPRotation(), repo.created.IPRotation)
	policy := IPRotation{Enabled: true, IntervalMinutes: 7, Strategy: "least_used"}
	_, err = svc.CreateGroup(ctx, &CreateGroupInput{Name: "g", Platform: PlatformOpenAI, RateMultiplier: 1, IPRotation: &policy})
	require.NoError(t, err)
	require.Equal(t, policy, repo.created.IPRotation)
	policy.IntervalMinutes = 0
	repo.created = nil
	_, err = svc.CreateGroup(ctx, &CreateGroupInput{Name: "g", Platform: PlatformOpenAI, RateMultiplier: 1, IPRotation: &policy})
	require.Error(t, err)
	require.Equal(t, "INVALID_IP_ROTATION", infraerrors.FromError(err).Reason)
	require.Nil(t, repo.created)
}

func TestGroupIPRotationUpdateAndDuplicate(t *testing.T) {
	ctx := context.Background()
	policy := IPRotation{Enabled: true, IntervalMinutes: 7, Strategy: "least_used"}
	original := &Group{ID: 10, Name: "g", Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 1, IPRotation: policy}
	repo := &groupRepoStubForAdmin{getByID: original}
	svc := &adminServiceImpl{groupRepo: repo}
	_, err := svc.UpdateGroup(ctx, 10, &UpdateGroupInput{Name: "renamed"})
	require.NoError(t, err)
	require.Equal(t, policy, repo.updated.IPRotation)
	disabled := policy
	disabled.Enabled = false
	_, err = svc.UpdateGroup(ctx, 10, &UpdateGroupInput{IPRotation: &disabled})
	require.NoError(t, err)
	require.Equal(t, disabled, repo.updated.IPRotation)
	bad := disabled
	bad.Strategy = "invalid"
	repo.updated = nil
	_, err = svc.UpdateGroup(ctx, 10, &UpdateGroupInput{IPRotation: &bad})
	require.Error(t, err)
	require.Equal(t, "INVALID_IP_ROTATION", infraerrors.FromError(err).Reason)
	require.Nil(t, repo.updated)
	original.IPRotation = policy
	copy := cloneGroupForDuplicate(original, "rotation-test")
	require.Equal(t, policy, copy.IPRotation)
	require.NotEqual(t, StatusActive, copy.Status)
}
