package user

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/ent"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

// All values and validators are synthetic. These tests do not generate OTPs,
// credentials, HTTP traffic, tokens, or a reusable authentication client.
type totpChallengeFixture struct {
	t               *testing.T
	value           any
	present         bool
	now, expires    int
	valid           bool
	claimed         any
	claimFound      bool
	claimErr        error
	first, fresh    *ent.User
	readErrAt       int
	reads, consumes int
	events          []string
	ctx             context.Context
	beforeConsume   func()
}

func newTOTPChallengeFixture(t *testing.T) *totpChallengeFixture {
	return &totpChallengeFixture{
		t: t, value: int(7), present: true, now: 100, expires: 600,
		valid: true, claimed: int(7), claimFound: true,
		first: &ent.User{ID: 7, Status: entuser.StatusActive, TwoFactorSecret: "fixture-factor-state", GroupUsers: 1},
		fresh: &ent.User{ID: 7, Status: entuser.StatusActive, TwoFactorSecret: "fixture-factor-state", GroupUsers: 2},
		ctx:   context.WithValue(context.Background(), totpFixtureContextKey{}, true),
	}
}

type totpFixtureContextKey struct{}

func (f *totpChallengeFixture) dependencies() totpChallengeDependencies {
	return totpChallengeDependencies{
		get: func(key string) (any, bool) {
			f.events = append(f.events, "get")
			if key != totpChallengePrefix+"fixture-session" {
				f.t.Fatal("lookup escaped its complete synthetic key")
			}
			return f.value, f.present && f.now < f.expires
		},
		consume: func(key string) (any, bool, error) {
			f.events = append(f.events, "consume")
			f.consumes++
			if key != totpChallengePrefix+"fixture-session" || f.consumes != 1 {
				f.t.Fatal("consume changed key or retried an uncertain operation")
			}
			if f.beforeConsume != nil {
				f.beforeConsume()
			}
			found := f.present && f.now < f.expires && f.claimFound
			f.present = false
			return f.claimed, found, f.claimErr
		},
		activeUser: func(ctx context.Context, uid int) (*ent.User, error) {
			f.events = append(f.events, "active")
			f.reads++
			if ctx != f.ctx || uid != 7 {
				f.t.Fatal("active-user lookup lost its context or changed UID")
			}
			if f.readErrAt == f.reads {
				return nil, errors.New("synthetic resolver failure")
			}
			if f.reads == 1 {
				return f.first, nil
			}
			return f.fresh, nil
		},
		validate: func(otp, secret string) bool {
			f.events = append(f.events, "validate")
			if otp != "fixture-input" || secret != "fixture-factor-state" {
				f.t.Fatal("validator received unexpected synthetic state")
			}
			return f.valid
		},
	}
}

func assertTOTPChallengeFailure(t *testing.T, u *ent.User, err error, code int) {
	t.Helper()
	var app serializer.AppError
	if u != nil || !errors.As(err, &app) || app.ErrCode() != code || app.RawError != nil {
		t.Fatal("expected a constant serializer failure with no usable user or raw dependency error")
	}
}

func TestEXTTOTPChallengeCreation(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "stored", true: "uncertain-store"}[fail], func(t *testing.T) {
			calls := 0
			id, err := createTOTPChallenge(func(key string, value any, ttl int) error {
				calls++
				if key != totpChallengePrefix+"fixture-session" || value != int(7) || ttl != 600 {
					t.Fatal("challenge write changed its key, UID, or original TTL")
				}
				if fail {
					return errors.New("synthetic uncertain write")
				}
				return nil
			}, "fixture-session", 7)
			if calls != 1 {
				t.Fatal("challenge creation retried its write")
			}
			if fail {
				if id != "" {
					t.Fatal("failed creation exposed a challenge ID")
				}
				assertTOTPChallengeFailure(t, nil, err, serializer.CodeInternalSetting)
			} else if err != nil || id != "fixture-session" {
				t.Fatal("successful creation did not return its stored challenge")
			}
		})
	}
	for _, uid := range []int{0, -1} {
		id, err := createTOTPChallenge(func(string, any, int) error {
			t.Fatal("invalid UID reached the store")
			return nil
		}, "fixture-session", uid)
		if id != "" {
			t.Fatal("invalid challenge creation returned an ID")
		}
		assertTOTPChallengeFailure(t, nil, err, serializer.CodeInternalSetting)
	}
	if id, err := createTOTPChallenge(nil, "fixture-session", 7); id != "" || err == nil {
		t.Fatal("a missing store must not create a challenge")
	}
}

func TestEXTTOTPChallengeRetryAndFreshUser(t *testing.T) {
	f := newTOTPChallengeFixture(t)
	f.valid = false
	u, err := verifyTOTPChallenge(f.ctx, "fixture-session", "fixture-input", f.dependencies())
	assertTOTPChallengeFailure(t, u, err, serializer.Code2FACodeErr)
	if f.consumes != 0 || !f.present || f.expires != 600 || !reflect.DeepEqual(f.events, []string{"get", "active", "validate"}) {
		t.Fatal("wrong OTP consumed, replaced, or extended its challenge")
	}
	f.valid, f.reads, f.events = true, 0, nil
	u, err = verifyTOTPChallenge(f.ctx, "fixture-session", "fixture-input", f.dependencies())
	if err != nil || u != f.fresh || u.GroupUsers != 2 || f.present || f.consumes != 1 || f.expires != 600 ||
		!reflect.DeepEqual(f.events, []string{"get", "active", "validate", "consume", "active"}) {
		t.Fatal("valid verification must consume once and return the freshly loaded user/group")
	}
}

func TestEXTTOTPChallengeMissingAndMalformed(t *testing.T) {
	for _, tc := range []struct {
		name             string
		value            any
		missing, expired bool
		code             int
	}{
		{name: "absent", missing: true, code: serializer.CodeNotFound},
		{name: "expired", expired: true, code: serializer.CodeNotFound},
		{name: "nil", code: serializer.CodeInternalSetting},
		{name: "string", value: "7", code: serializer.CodeInternalSetting},
		{name: "int64", value: int64(7), code: serializer.CodeInternalSetting},
		{name: "float64", value: float64(7), code: serializer.CodeInternalSetting},
		{name: "zero", value: int(0), code: serializer.CodeInternalSetting},
		{name: "negative", value: int(-1), code: serializer.CodeInternalSetting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTOTPChallengeFixture(t)
			f.value, f.present = tc.value, !tc.missing
			if tc.expired {
				f.now = f.expires
			}
			u, err := verifyTOTPChallenge(f.ctx, "fixture-session", "fixture-input", f.dependencies())
			assertTOTPChallengeFailure(t, u, err, tc.code)
			if f.reads != 0 || f.consumes != 0 {
				t.Fatal("missing or malformed challenge reached user resolution or consumption")
			}
		})
	}
}

func TestEXTTOTPChallengeMissingDependencies(t *testing.T) {
	for _, missing := range []string{"get", "consume", "activeUser", "validate"} {
		t.Run(missing, func(t *testing.T) {
			f := newTOTPChallengeFixture(t)
			d := f.dependencies()
			switch missing {
			case "get":
				d.get = nil
			case "consume":
				d.consume = nil
			case "activeUser":
				d.activeUser = nil
			case "validate":
				d.validate = nil
			}
			u, err := verifyTOTPChallenge(f.ctx, "fixture-session", "fixture-input", d)
			assertTOTPChallengeFailure(t, u, err, serializer.CodeInternalSetting)
			if len(f.events) != 0 {
				t.Fatal("missing dependency allowed a partial verification")
			}
		})
	}
	f := newTOTPChallengeFixture(t)
	u, err := verifyTOTPChallenge(f.ctx, "", "fixture-input", f.dependencies())
	assertTOTPChallengeFailure(t, u, err, serializer.CodeNotFound)
	if len(f.events) != 0 {
		t.Fatal("an empty challenge reached its dependencies")
	}
}

func TestEXTTOTPChallengeAccountStateGuards(t *testing.T) {
	for _, late := range []bool{false, true} {
		for _, state := range []string{"resolver-error", "nil", "inactive", "banned", "wrong-uid", "no-factor", "changed-factor"} {
			if !late && state == "changed-factor" {
				continue
			}
			t.Run(map[bool]string{false: "before/", true: "after/"}[late]+state, func(t *testing.T) {
				f := newTOTPChallengeFixture(t)
				u := f.first
				if late {
					u = f.fresh
				}
				switch state {
				case "resolver-error":
					f.readErrAt = 1
					if late {
						f.readErrAt = 2
					}
				case "nil":
					if late {
						f.fresh = nil
					} else {
						f.first = nil
					}
				case "inactive":
					u.Status = entuser.StatusInactive
				case "banned":
					u.Status = entuser.StatusManualBanned
				case "wrong-uid":
					u.ID = 8
				case "no-factor":
					u.TwoFactorSecret = ""
				case "changed-factor":
					u.TwoFactorSecret = "different-fixture-factor-state"
				}
				result, err := verifyTOTPChallenge(f.ctx, "fixture-session", "fixture-input", f.dependencies())
				assertTOTPChallengeFailure(t, result, err, serializer.CodeNotFound)
				wantConsumes := 0
				if late {
					wantConsumes = 1
				}
				if f.consumes != wantConsumes || f.present == late || f.expires != 600 {
					t.Fatal("account-state rejection consumed early or restored/extended a consumed challenge")
				}
			})
		}
	}
}

func TestEXTTOTPChallengeConsumeFailures(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		value                   any
		found, expired, failure bool
		code                    int
	}{
		{name: "lost-claim", code: serializer.CodeNotFound},
		{name: "expires-after-peek", found: true, expired: true, code: serializer.CodeNotFound},
		{name: "uncertain-error", found: true, value: int(7), failure: true, code: serializer.CodeInternalSetting},
		{name: "malformed", found: true, value: "7", code: serializer.CodeInternalSetting},
		{name: "nil", found: true, code: serializer.CodeInternalSetting},
		{name: "different-uid", found: true, value: int(8), code: serializer.CodeInternalSetting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTOTPChallengeFixture(t)
			f.claimed, f.claimFound = tc.value, tc.found
			if tc.failure {
				f.claimErr = errors.New("synthetic uncertain consume")
			}
			if tc.expired {
				f.beforeConsume = func() { f.now = f.expires }
			}
			u, err := verifyTOTPChallenge(f.ctx, "fixture-session", "fixture-input", f.dependencies())
			assertTOTPChallengeFailure(t, u, err, tc.code)
			if f.consumes != 1 || f.reads != 1 || f.present || f.expires != 600 {
				t.Fatal("consume rejection retried, changed UID, or restored/extended the challenge")
			}
		})
	}
}
