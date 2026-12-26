// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const authnEnv = "AGENTRQ_AUTHN_ENABLED"

// switched is signInAddOn, turned on by authnEnv too.
func switched() []addon.AddOn {
	a := signInAddOn()
	a.EnabledEnv = authnEnv
	return []addon.AddOn{a}
}

// authnBlock is the add-on's block as the admin's config page is sent it.
func (u *upgrade) authnBlock(cfg Config) entity.AppConfiguration {
	u.t.Helper()
	for _, b := range mustList(u.t, cfg.AppConfig) {
		if b.Key == "authn" {
			return b
		}
	}
	u.t.Fatal("no authn block")
	return entity.AppConfiguration{}
}

// wantOn checks what is stored, what the server runs with, and which variable
// the page names.
func (u *upgrade) wantOn(cfg Config, stored, on bool, env string) {
	u.t.Helper()
	b := u.authnBlock(cfg)
	var block struct{ Enabled bool }
	if err := json.Unmarshal(b.Value, &block); err != nil {
		u.t.Fatal(err)
	}
	built, _, err := buildAddOns(cfg.ConfigSvc, noHost)
	if err != nil {
		u.t.Fatal(err)
	}
	if block.Enabled != stored || (len(built) == 1) != on || b.AddOn.EnabledEnv != env {
		u.t.Errorf("stored %t, on %t, by %q; want %t, %t, %q", block.Enabled, len(built) == 1, b.AddOn.EnabledEnv, stored, on, env)
	}
}

// The variable turns the add-on on over what is stored, which it leaves as it
// is, so without it the stored value decides again.
func TestTheVariableTurnsAnAddOnOn(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, switched(), func(cfg Config) { u.wantOn(cfg, false, false, "") })
		var off []model.AppConfiguration
		u.start(bundledConfig, switched(), func(cfg Config) { off = u.rows(cfg) })
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.wantOn(cfg, false, true, authnEnv)
			if !slices.Equal(u.rows(cfg), off) {
				u.t.Error("the variable changed what is stored")
			}
		})
		for _, val := range []string{"", "false", "maybe-hunter2"} {
			u.t.Setenv(authnEnv, val)
			u.start(bundledConfig, switched(), func(cfg Config) { u.wantOn(cfg, false, false, "") })
		}
		if n := strings.Count(u.log.String(), "ignored the env var"); n != 1 || !strings.Contains(u.log.String(), authnEnv) || strings.Contains(u.log.String(), "hunter2") {
			u.t.Errorf("the log names the unreadable variable %d times, want once and never its value:\n%s", n, u.log)
		}
		// False is not off: an admin may still turn it on.
		u.t.Setenv(authnEnv, "false")
		u.start(bundledConfig, switched(), func(cfg Config) { u.turn(cfg, true) })
		u.start(bundledConfig, switched(), func(cfg Config) { u.wantOn(cfg, true, true, "") })
	})
}

// Never stored, the add-on is seeded off, so removing the variable turns it
// off.
func TestTheVariableTurnsOnAnAddOnNeverStored(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, switched(), func(cfg Config) { u.wantOn(cfg, false, true, authnEnv) })
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, switched(), func(cfg Config) { u.wantOn(cfg, false, false, "") })
	})
}

// An add-on that names no variable is turned on by none.
func TestAnAddOnThatNamesNoVariableIgnoresIt(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, onlySignIn(), func(cfg Config) { u.wantOn(cfg, false, false, "") })
	})
}

// Turned on by the variable, the add-on owns what it took over once it
// served; removing the variable leaves it so, as turning it off does.
func TestAnAddOnTheVariableTurnsOnOwnsWhatItTookOver(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		u.t.Setenv(authnEnv, "true")
		// This start ends before it serves: the block still follows.
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.want(cfg, "authn", fromAdmin)
			u.save(cfg, "auth", strings.Replace(savedAuth, "admin-id", "last-id", 1))
		})
		const last = "google last-id/admin-secret github gh-id/gh-secret okta/okta-secret"
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.want(cfg, "authn", last)
			u.served(cfg)
			u.save(cfg, "auth", strings.Replace(savedAuth, "admin-id", "stale-id", 1))
		})
		u.t.Setenv(authnEnv, "")
		for range 2 {
			u.start(withoutProviders, switched(), func(cfg Config) {
				u.want(cfg, "authn", last)
				u.wantOn(cfg, false, false, "")
			})
		}
	})
}

// pickySwitched is switched, refusing, while it is on alone, a client id
// without its secret.
func pickySwitched() []addon.AddOn {
	linked := switched()
	linked[0].Check = func(c addon.Config) error {
		if on, err := addon.Enabled(c, linked[0]); err != nil || !on {
			return err
		}
		var p providers
		if err := c.Populate("authn", &p); err != nil {
			return err
		}
		// In order, so what a test expects is always the one named.
		for i, one := range []client{p.Google, p.GitHub} {
			if (one.ClientID == "") != (one.ClientSecret == "") {
				return fmt.Errorf("authn.%s needs both", []string{"google", "github"}[i])
			}
		}
		return nil
	}
	return linked
}

// started is the add-on as the page is sent it once the server has built it.
func (u *upgrade) started(cfg Config) *entity.AppConfigurationAddOn {
	u.t.Helper()
	_, off, err := buildAddOns(cfg.ConfigSvc, noHost)
	if err != nil {
		u.t.Fatal(err)
	}
	addOnsBuilt(cfg.AppConfig, off)
	return u.authnBlock(cfg).AddOn
}

// What the add-on copied while it was off, when its check let it, and refuses
// once the variable turns it on, never stops the server: it starts without
// the add-on, which still follows, says why, and is on once it is mended.
func TestTheVariableNeverStopsTheServerOverACopiedSetting(t *testing.T) {
	const reason = "authn.google needs both"
	linked := pickySwitched()
	half := strings.Replace(savedAuth, `"admin-secret"`, `""`, 1)
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(cfg Config) { u.save(cfg, "auth", half) })
		u.start(bundledConfig, linked, nil)
		u.t.Setenv(authnEnv, "true")
		var first []model.AppConfiguration
		for i := range 2 {
			u.start(bundledConfig, linked, func(cfg Config) {
				u.wantOn(cfg, false, false, authnEnv)
				if got := u.started(cfg); got.OffReason != reason {
					u.t.Errorf("the page is told %+v", got)
				}
				u.want(cfg, "authn", "google admin-id/ github gh-id/gh-secret okta/okta-secret")
				if i == 0 {
					first = u.rows(cfg)
				} else if !slices.Equal(u.rows(cfg), first) {
					u.t.Error("the next start wrote to the config")
				}
			})
		}
		if n := strings.Count(u.log.String(), "the server starts without it"); n != 2 || !strings.Contains(u.log.String(), reason) {
			u.t.Errorf("the log says it %d times, want at each start:\n%s", n, u.log)
		}
		// Every other block is saved, and what mends it is taken over.
		u.start(bundledConfig, linked, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", fromAdmin)
			u.wantOn(cfg, false, true, authnEnv)
			if got := u.started(cfg); got.OffReason != "" {
				u.t.Errorf("on, the page is told %+v", got)
			}
		})
	})
}

// So does what an admin saved in the add-on's own block while it was off,
// which they mend there.
func TestTheVariableNeverStopsTheServerOverASavedSetting(t *testing.T) {
	const saved = `{"enabled":false,"google":{"clientId":"half-id","clientSecret":"%s"},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(cfg Config) { u.save(cfg, "authn", fmt.Sprintf(saved, "")) })
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", "google half-id/ github /")
			u.wantOn(cfg, false, false, authnEnv)
			u.save(cfg, "authn", fmt.Sprintf(saved, "whole-secret"))
		})
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", "google half-id/whole-secret github /")
			u.wantOn(cfg, false, true, authnEnv)
		})
	})
}

// A rollback to a setting whose source is gone makes it the add-on's own, which
// is not to have been on: the server starts without it still.
func TestARolledBackAddOnThatHasNeverBeenOnIsHeldBack(t *testing.T) {
	linked := pickySwitched()
	const github = `"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`
	onEachDatabase(t, func(u *upgrade) {
		u.start(withoutProviders, linked, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"half-id","clientSecret":""},`+github)
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"","clientSecret":""},`+github)
			past, err := cfg.AppConfig.Histories(context.Background())
			if err != nil || len(past.Histories) == 0 {
				u.t.Fatal(past, err)
			}
			if _, err = cfg.AppConfig.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: past.Histories[0].Version, Reason: "why"}); err != nil {
				u.t.Fatal(err)
			}
		})
		u.t.Setenv(authnEnv, "true")
		u.start(withoutProviders, linked, func(cfg Config) {
			u.want(cfg, "authn", "google half-id/ github /")
			u.wantOn(cfg, false, false, authnEnv)
		})
	})
}

// One that has been on without anything to take over has been on all the same.
func TestAnAddOnThatRanWithNothingTakenOverIsNeverHeldBack(t *testing.T) {
	linked := pickySwitched()
	linked[0].Adopts = linked[0].Adopts[:1]
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID", "")
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET", "")
		u.start(bundledConfig, nil, func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", "google / github /")
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
		})
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"","clientSecret":""},"github":{"clientId":"half-id","clientSecret":""},"oauth2Providers":[]}`)
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil || !strings.Contains(err.Error(), "authn.github needs both") {
				u.t.Errorf("the start: %v", err)
			}
		})
	})
}

// So has one that ran before a release of it took anything over.
func TestAnAddOnThatRanBeforeItAdoptedIsNeverHeldBack(t *testing.T) {
	before, after := switched(), pickySwitched()
	before[0].Adopts = nil
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, before, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"half-id","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
		})
		u.start(bundledConfig, after, func(cfg Config) {
			if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil || !strings.Contains(err.Error(), "authn.google needs both") {
				u.t.Errorf("the start: %v", err)
			}
		})
	})
}

// What the add-on refused while it was on is not taken over by the start its
// variable is gone for: it would stop the one the variable is back for.
func TestTheVariableGoneAndBackNeverStopsTheServer(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID", "")
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET", "")
		u.start(bundledConfig, nil, func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		for _, val := range []string{"true", "", "true", "", "true"} {
			u.t.Setenv(authnEnv, val)
			u.start(bundledConfig, linked, func(cfg Config) {
				u.want(cfg, "authn", "google / github gh-id/gh-secret okta/okta-secret")
				if val == "" {
					u.wantOn(cfg, false, false, "")
					u.servedOff(cfg)
					return
				}
				u.wantOn(cfg, false, true, authnEnv)
				u.served(cfg)
			})
		}
		// Mended, it is taken over, even while the add-on is off.
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, linked, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		u.start(bundledConfig, linked, func(cfg Config) { u.want(cfg, "authn", fromAdmin) })
	})
}

// servedOff is a server that listened with the add-on off.
func (u *upgrade) servedOff(cfg Config) {
	u.t.Helper()
	if err := recordAddOnsOn(context.Background(), cfg.AppConfig, nil)(); err != nil {
		u.t.Fatal(err)
	}
}

// stricter is a later release's Check: it refuses a's block whenever a is on.
func stricter(a addon.AddOn) func(addon.Config) error {
	return func(c addon.Config) error {
		if on, _ := addon.Enabled(c, a); on {
			return errors.New("a stricter release")
		}
		return nil
	}
}

// What an admin saves while the add-on is off again, its variable gone, never
// stops the server the variable is back for: the last one ran without it too.
func TestTheVariableBackOverASettingSavedMeanwhile(t *testing.T) {
	linked := pickySwitched()
	const saved = `{"enabled":false,"google":{"clientId":"half-id","clientSecret":"%s"},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, u.served)
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.servedOff(cfg)
			u.save(cfg, "authn", fmt.Sprintf(saved, ""))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.wantOn(cfg, false, false, authnEnv)
			if got := u.started(cfg); got.OffReason != "authn.google needs both" {
				u.t.Errorf("the page is told %+v", got)
			}
			u.servedOff(cfg)
			u.save(cfg, "authn", fmt.Sprintf(saved, "whole-secret"))
		})
		// On again, it is relied on again.
		u.start(bundledConfig, linked, func(cfg Config) {
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
		})
		linked[0].Check = stricter(linked[0])
		u.start(bundledConfig, linked, func(cfg Config) {
			if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil {
				u.t.Error("the add-on that was on is held off")
			}
		})
		linked[0].Check = pickySwitched()[0].Check
	})
}

// One the server could not build was not turned off: it has been on, and is
// never held off, which would sign people in without it.
func TestAnAddOnNotBuiltHasStillBeenOn(t *testing.T) {
	linked := pickySwitched()
	build := linked[0].Build
	for name, why := range map[string]error{"license": addon.ErrNotLicensed, "dependency": addon.ErrDependencyOff} {
		t.Run(name, func(t *testing.T) {
			onEachDatabase(t, func(u *upgrade) {
				u.t.Setenv(authnEnv, "true")
				u.start(bundledConfig, linked, u.served)
				linked[0].Build = func(addon.Host) (addon.Parts, error) { return addon.Parts{}, why }
				defer func() { linked[0].Build = build }()
				u.start(bundledConfig, linked, u.servedOff) // on, and not built
				linked[0].Build = build
				linked[0].Check = stricter(linked[0])
				defer func() { linked[0].Check = pickySwitched()[0].Check }()
				u.start(bundledConfig, linked, func(cfg Config) {
					if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil {
						u.t.Error("the add-on that was on is held off")
					}
				})
			})
		})
	}
}

// So does a server that was not built with the add-on.
func TestTheVariableAfterAServerWithoutTheAddOn(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, u.served)
		linked[0].Check = stricter(linked[0])
		// One that never served, as on a port in use, tells nothing.
		u.start(bundledConfig, nil, nil)
		u.start(bundledConfig, linked, func(cfg Config) {
			if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil {
				u.t.Error("the add-on that was on is held off")
			}
		})
		u.start(bundledConfig, nil, u.servedOff)
		u.start(bundledConfig, linked, func(cfg Config) { u.wantOn(cfg, false, false, authnEnv) })
		linked[0].Check = pickySwitched()[0].Check
	})
}

// What the server no longer reads and keeps in the row for an older release
// does not hide that the add-on ran.
func TestADroppedSettingDoesNotHideThatTheAddOnRan(t *testing.T) {
	linked := switched()
	stricter := false
	linked[0].Check = func(c addon.Config) error {
		var auth struct{ Google client }
		if err := c.Populate("auth", &auth); err != nil {
			return err
		}
		if on, _ := addon.Enabled(c, linked[0]); on && (auth.Google.ClientID != "" || stricter) {
			return errors.New("refused")
		}
		return nil
	}
	onEachDatabase(t, func(u *upgrade) {
		stricter = false
		u.start(bundledConfig, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		u.t.Setenv(authnEnv, "true")
		u.start(withoutProviders, linked, func(cfg Config) {
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
		})
		stricter = true
		u.start(withoutProviders, linked, func(cfg Config) {
			if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil {
				u.t.Error("the add-on that was on is held off")
			}
		})
	})
}

// One instance of several may start without the variable after another with it
// has read the config and before it serves: what it copies, the add-on off, is
// not recorded as what the other ran with, and stops no start.
func TestAnInstanceWithoutTheVariableStartsMeanwhile(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID", "")
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET", "")
		u.start(bundledConfig, nil, func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(with Config) {
			u.wantOn(with, false, true, authnEnv)
			u.t.Setenv(authnEnv, "")
			u.start(bundledConfig, linked, func(cfg Config) {
				u.want(cfg, "authn", "google admin-id/ github gh-id/gh-secret okta/okta-secret")
			})
			u.served(with)
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.wantOn(cfg, false, false, authnEnv)
			u.save(cfg, "auth", savedAuth)
		})
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", fromAdmin)
			u.wantOn(cfg, false, true, authnEnv)
		})
	})
}

// One saved as on is not held back: it is on without the variable too, so the
// start stops as it does then, and the log does not say otherwise.
func TestAnAddOnSavedAsOnIsNotHeldBack(t *testing.T) {
	picky := pickySwitched()
	lax := switched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, lax, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":true,"google":{"clientId":"half-id","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)
		})
		for _, val := range []string{"", "true"} {
			u.t.Setenv(authnEnv, val)
			u.start(bundledConfig, picky, func(cfg Config) {
				if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil || !strings.Contains(err.Error(), "authn.google needs both") {
					u.t.Errorf("with %q, the start: %v", val, err)
				}
			})
		}
		if strings.Contains(u.log.String(), "the server starts without it") {
			u.t.Errorf("the log says it starts:\n%s", u.log)
		}
	})
}

// One held off takes over nothing it would refuse once it is on, so mending
// what the page names is enough.
func TestAnAddOnHeldBackCopiesNothingItRefuses(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"env-id","clientSecret":"env-secret"},"github":{"clientId":"half-id","clientSecret":""},"oauth2Providers":[]}`)
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			if got := u.started(cfg); got.OffReason != "authn.github needs both" {
				u.t.Errorf("the page is told %+v", got)
			}
			// As the page does: the block as shown, with the one field filled in.
			b := u.authnBlock(cfg)
			whole := strings.Replace(string(b.Value), `"clientId":"half-id","clientSecret":""`, `"clientId":"half-id","clientSecret":"whole-secret"`, 1)
			if _, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Revision: b.Revision, Value: json.RawMessage(whole)}); err != nil || whole == string(b.Value) {
				u.t.Fatal(whole, err)
			}
		})
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", "google env-id/env-secret github half-id/whole-secret okta/okta-secret")
			u.wantOn(cfg, false, true, authnEnv)
		})
	})
}

// A save of one held off that it would still refuse is refused, with why: it
// would look saved and leave the add-on off.
func TestASaveOfAnAddOnHeldBackIsCheckedAsOn(t *testing.T) {
	const saved = `{"enabled":false,"google":{"clientId":"half-id","clientSecret":""},"github":{"clientId":"%s","clientSecret":""},"oauth2Providers":[]}`
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(cfg Config) { u.save(cfg, "authn", fmt.Sprintf(saved, "")) })
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			before := u.rows(cfg)
			_, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Value: json.RawMessage(fmt.Sprintf(saved, "another"))})
			var refused *entity.AppConfigurationError
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), "authn.google needs both") {
				u.t.Errorf("a save it still refuses: %v", err)
			}
			if !slices.Equal(u.rows(cfg), before) {
				u.t.Error("it was stored")
			}
		})
	})
}

// So is one that another add-on would refuse once it is on: it would stay off
// after the restart the page asks for.
func TestASaveOfAnAddOnHeldBackIsCheckedByTheOthersToo(t *testing.T) {
	const saved = `{"enabled":false,"google":{"clientId":"%s","clientSecret":"secret"},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`
	linked := switched()
	beside := addon.AddOn{Name: "beside", Block: "beside", Defaults: []byte("enabled: false\n"), Check: func(c addon.Config) error {
		var authn struct{ Google client }
		if err := c.Populate("authn", &authn); err != nil {
			return err
		}
		if on, _ := addon.Enabled(c, linked[0]); on && authn.Google.ClientID != "good" {
			return errors.New("beside wants the good client")
		}
		return nil
	}, Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil }}
	linked = append(linked, beside)
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(cfg Config) { u.save(cfg, "authn", fmt.Sprintf(saved, "bad")) })
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			if got := u.started(cfg); !strings.Contains(got.OffReason, "with it on, beside refuses") {
				u.t.Fatalf("the page is told %+v", got)
			}
			_, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Value: json.RawMessage(fmt.Sprintf(saved, "worse"))})
			var refused *entity.AppConfigurationError
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), "beside wants the good client") {
				u.t.Errorf("a save another still refuses: %v", err)
			}
			u.save(cfg, "authn", fmt.Sprintf(saved, "good"))
		})
		// Stored as it was sent, off, and on by the variable alone.
		u.start(bundledConfig, linked, func(cfg Config) { u.wantOn(cfg, false, true, authnEnv) })
	})
}

// An instance that read the config before another recorded the add-on as on,
// and serves after it without, still records that it is off again.
func TestAnInstanceWithoutTheVariableServesLast(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(without Config) {
			u.t.Setenv(authnEnv, "true")
			u.start(bundledConfig, linked, u.served)
			u.t.Setenv(authnEnv, "")
			u.servedOff(without)
			u.save(without, "authn", `{"enabled":false,"google":{"clientId":"half-id","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) { u.wantOn(cfg, false, false, authnEnv) })
	})
}

// A sign-in setting the add-on refused, and has nothing for, was not taken
// over: the page goes on saying it will move.
func TestWhatAnAddOnRefusedWasNotTakenOver(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID", "")
		u.t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET", "")
		u.start(bundledConfig, nil, func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
			for _, b := range mustList(u.t, cfg.AppConfig) {
				if want := []string{"github", "oauth2Providers"}; b.Key == "auth" && !slices.Equal(b.TakenOver, want) {
					u.t.Errorf("taken over %v, want %v", b.TakenOver, want)
				}
			}
		})
	})
}

// While the variable holds an add-on on, a rollback leaves enabled as it is, as
// a save must.
func TestARollbackLeavesEnabledUnderTheVariable(t *testing.T) {
	block := func(enabled bool, id string) string {
		return fmt.Sprintf(`{"enabled":%t,"google":{"clientId":"%s","clientSecret":"secret"},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`, enabled, id)
	}
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.save(cfg, "authn", block(false, "first"))
			u.save(cfg, "authn", block(true, "second"))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, switched(), func(cfg Config) {
			past, err := cfg.AppConfig.Histories(context.Background())
			if err != nil || len(past.Histories) == 0 {
				u.t.Fatal(past, err)
			}
			if _, err := cfg.AppConfig.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: past.Histories[0].Version, Reason: "why"}); err != nil {
				u.t.Fatal(err)
			}
		})
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.want(cfg, "authn", "google first/secret github /")
			u.wantOn(cfg, true, true, "")
		})
	})
}

// An add-on that has been on is relied on: one that then refuses its settings
// stops the start, with the reason, and is never quietly off. Its rollback to
// such settings is refused.
func TestAnAddOnThatHasBeenOnIsNeverHeldBack(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, linked, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"half-id","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
			past, err := cfg.AppConfig.Histories(context.Background())
			if err != nil || len(past.Histories) == 0 {
				u.t.Fatal(past, err)
			}
			_, err = cfg.AppConfig.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: past.Histories[0].Version, Reason: "why"})
			if err == nil || !strings.Contains(err.Error(), "authn.google needs both") {
				u.t.Errorf("the rollback: %v", err)
			}
		})
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.save(cfg, "authn", `{"enabled":false,"google":{"clientId":"half-id","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			if _, _, err := buildAddOns(cfg.ConfigSvc, noHost); err == nil || !strings.Contains(err.Error(), "authn.google needs both") {
				u.t.Errorf("the start: %v", err)
			}
		})
	})
}

// A setting the add-on refuses only while it is on is not taken over by one
// the variable turned on: the server starts, and the add-on's own checks see
// it on.
func TestTheVariableIsSeenByTheAddOnsCheck(t *testing.T) {
	linked := pickySwitched()
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, nil, func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", "google env-id/env-secret github gh-id/gh-secret okta/okta-secret")
			u.wantOn(cfg, false, true, authnEnv)
			// So is a save.
			_, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Value: json.RawMessage(`{"enabled":false,"google":{"clientId":"x","clientSecret":""}}`)})
			var refused *entity.AppConfigurationError
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), "authn.google needs both") {
				u.t.Errorf("a save the add-on that is on refuses: %v", err)
			}
		})
	})
}

// While the variable turns it on, a save can't change enabled, and any other
// setting can.
func TestASaveCantTurnOffWhatTheVariableTurnsOn(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, switched(), func(cfg Config) {
			before := u.rows(cfg)
			for _, enabled := range []string{"true", `"no"`, "[]", "null"} {
				_, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Value: json.RawMessage(`{"enabled":` + enabled + `}`)})
				var refused *entity.AppConfigurationError
				if !errors.As(err, &refused) || !strings.Contains(err.Error(), authnEnv) {
					u.t.Errorf("enabled %s saved: %v", enabled, err)
				}
			}
			if !slices.Equal(u.rows(cfg), before) {
				u.t.Error("a refused save was stored")
			}
			// As the page does, with the revision it was shown at.
			for _, enabled := range []string{`"enabled":false,`, ""} {
				if _, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Revision: u.authnBlock(cfg).Revision,
					Value: json.RawMessage(`{` + enabled + `"google":{"clientId":"new-id","clientSecret":"••••••••"},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`)}); err != nil {
					u.t.Fatal(err)
				}
			}
		})
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.want(cfg, "authn", "google new-id/env-secret github /")
			u.wantOn(cfg, false, true, authnEnv)
		})
	})
}

// One that leaves enabled out keeps what is stored, which decides again once
// the variable is gone.
func TestASaveWithoutEnabledKeepsItUnderTheVariable(t *testing.T) {
	const others = `"google":{"clientId":"","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, switched(), func(cfg Config) { u.save(cfg, "authn", `{"enabled":true,`+others) })
		u.t.Setenv(authnEnv, "true")
		u.start(bundledConfig, switched(), func(cfg Config) {
			u.save(cfg, "authn", `{`+others)
			u.wantOn(cfg, true, true, authnEnv)
		})
		u.t.Setenv(authnEnv, "")
		u.start(bundledConfig, switched(), func(cfg Config) { u.wantOn(cfg, true, true, "") })
	})
}

// Two servers that start at once, both with the variable, are both on and
// leave one set of rows, the add-on off in it.
func TestTwoServersStartingTogetherWithTheVariable(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(bundledConfig, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		u.t.Setenv(authnEnv, "true")
		withAddOns(u.t, switched()...)
		base, err := withAddOnDefaults(bundledConfig(u.t))
		if err != nil {
			u.t.Fatal(err)
		}
		var wg sync.WaitGroup
		cfgs := make([]Config, 4)
		for i := range cfgs {
			// Each on connections of its own, as another process has.
			db, err := openDatabase(base)
			if err != nil {
				u.t.Fatal(err)
			}
			defer db.Close(context.Background())
			c, err := appconfig.New(appconfig.Params{DB: db, Base: base, Key: testTokenKey, AddOns: addOnBlocks(), Adopts: addOnAdoptions(), CheckAddOn: checkAddOnBlock})
			if err != nil {
				u.t.Fatal(err)
			}
			cfgs[i] = Config{DB: db, AppConfig: c}
			wg.Go(func() {
				var err error
				if cfgs[i].ConfigSvc, err = c.Load(context.Background()); err != nil {
					u.t.Errorf("start %d: %v", i, err)
				}
			})
		}
		wg.Wait()
		for _, cfg := range cfgs {
			if cfg.ConfigSvc == nil {
				continue
			}
			u.want(cfg, "authn", fromAdmin)
			u.wantOn(cfg, false, true, authnEnv)
			u.served(cfg)
		}
		if n := strings.Count(u.log.String(), "took a setting over"); n != 3 {
			u.t.Errorf("%d settings taken over, want the 3 once", n)
		}
	})
}

// The page is told why an add-on that is turned on is off.
func TestThePageIsToldWhatTheStartMadeOfAnAddOn(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.t.Setenv(authnEnv, "true")
		licensed := errors.New("")
		linked := switched()
		linked[0].Build = func(addon.Host) (addon.Parts, error) {
			if licensed != nil {
				return addon.Parts{}, fmt.Errorf("the server runs as agplv3: %w", addon.ErrNotLicensed)
			}
			return addon.Parts{}, nil
		}
		u.start(bundledConfig, linked, func(cfg Config) {
			got := u.started(cfg)
			if got.OffReason != "the server runs as agplv3: not licensed" || got.EnabledEnv != authnEnv {
				u.t.Errorf("unlicensed: %+v", got)
			}
			// Its settings go on following: it was never on.
			u.servedOff(cfg)
			u.save(cfg, "auth", savedAuth)
		})
		licensed = nil
		u.start(bundledConfig, linked, func(cfg Config) {
			u.want(cfg, "authn", fromAdmin)
			got := u.started(cfg)
			if got.OffReason != "" {
				u.t.Errorf("licensed: %+v", got)
			}
		})
	})
	addOnsBuilt(nil, nil) // a server with no stored config is told nothing
}

// The server itself tells the page, as it starts.
func TestAStartTellsThePageWhyAnAddOnIsOff(t *testing.T) {
	linked := switched()
	linked[0].Build = func(addon.Host) (addon.Parts, error) { return addon.Parts{}, addon.ErrNotLicensed }
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	t.Setenv("AGENTRQ_STORAGE_DIR", t.TempDir())
	t.Setenv(authnEnv, "true")
	u := &upgrade{t: t}
	u.start(bundledConfig, linked, func(cfg Config) {
		cfg.App.Port, cfg.Web, cfg.InTest = 0, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}, true
		a, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := u.authnBlock(cfg).AddOn; got.OffReason != "not licensed" || got.EnabledEnv != authnEnv {
			t.Errorf("the page is told %+v", got)
		}
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.Shutdown(stop); err != nil {
			t.Fatal(err)
		}
	})
}
