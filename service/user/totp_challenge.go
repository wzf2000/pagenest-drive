package user

import (
	"context"

	"github.com/wzf2000/pagenest-drive/ent"
	entuser "github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	totpChallengePrefix = "user_2fa_"
	totpChallengeTTL    = 600
)

// The narrow function dependencies allow defensive tests without generating
// real OTPs, issuing tokens, or changing the cache.Driver contract.
type totpChallengeDependencies struct {
	get        func(string) (any, bool)
	consume    func(string) (any, bool, error)
	activeUser func(context.Context, int) (*ent.User, error)
	validate   func(string, string) bool
}

func createTOTPChallenge(set func(string, any, int) error, sessionID string, uid int) (string, error) {
	if set == nil || sessionID == "" || uid <= 0 {
		return "", serializer.NewError(serializer.CodeInternalSetting, "Failed to create 2FA session", nil)
	}
	if err := set(totpChallengePrefix+sessionID, uid, totpChallengeTTL); err != nil {
		// The write may have reached the store. Do not retry, expose the ID, or
		// restore/delete a possibly uncertain entry; its original TTL bounds it.
		return "", serializer.NewError(serializer.CodeInternalSetting, "Failed to create 2FA session", nil)
	}
	return sessionID, nil
}

func verifyTOTPChallenge(ctx context.Context, sessionID, otp string, dep totpChallengeDependencies) (*ent.User, error) {
	if sessionID == "" {
		return nil, serializer.NewError(serializer.CodeNotFound, "Session not found", nil)
	}
	if dep.get == nil || dep.consume == nil || dep.activeUser == nil || dep.validate == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to verify 2FA session", nil)
	}

	key := totpChallengePrefix + sessionID
	raw, found := dep.get(key)
	if !found {
		return nil, serializer.NewError(serializer.CodeNotFound, "Session not found", nil)
	}
	uid, ok := raw.(int)
	if !ok || uid <= 0 {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Invalid 2FA session", nil)
	}

	u, err := dep.activeUser(ctx, uid)
	if err != nil || !activeTOTPChallengeUser(u, uid) {
		return nil, serializer.NewError(serializer.CodeNotFound, "User not found", nil)
	}
	secret := u.TwoFactorSecret
	if !dep.validate(otp, secret) {
		// A typing mistake must retain the existing challenge and its original
		// deadline. Another successful request or natural expiry may still win.
		return nil, serializer.NewError(serializer.Code2FACodeErr, "Incorrect 2FA code", nil)
	}

	claimed, found, err := dep.consume(key)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to consume 2FA session", nil)
	}
	if !found {
		return nil, serializer.NewError(serializer.CodeNotFound, "Session not found", nil)
	}
	claimedUID, ok := claimed.(int)
	if !ok || claimedUID != uid {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Invalid 2FA session", nil)
	}

	// Consumption cannot form a transaction with SQL. Narrow the state-change
	// window, return the fresh group, and never restore a consumed challenge if
	// the account or MFA state changed or this final read failed.
	fresh, err := dep.activeUser(ctx, uid)
	if err != nil || !activeTOTPChallengeUser(fresh, uid) || fresh.TwoFactorSecret != secret {
		return nil, serializer.NewError(serializer.CodeNotFound, "User not found", nil)
	}
	return fresh, nil
}

func activeTOTPChallengeUser(u *ent.User, uid int) bool {
	return u != nil && u.ID == uid && u.Status == entuser.StatusActive && u.TwoFactorSecret != ""
}
