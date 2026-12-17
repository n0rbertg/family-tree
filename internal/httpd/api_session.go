package httpd

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"familytree/internal/auth"
	"familytree/internal/i18n"
)

// --- GET /api/public -------------------------------------------------------------

// publicJSON is all the application says to somebody who is not signed in:
// whether there is a site to sign in to and which language to greet them
// in. No names, no counts.
type publicJSON struct {
	// Initialised: at least one account exists. On a site that is not, the
	// join page says that the site is not set up yet.
	Initialised bool `json:"initialised"`
	// Lang is the language the browser asks for, if the application speaks
	// it, else Hungarian. The page lets "?lang=" in its own address win
	// (the redirect from the optional English alias host adds lang=en).
	Lang  string   `json:"lang"`
	Langs []string `json:"langs"`
}

func (s *Server) apiPublic(c *call) (any, error) {
	// Account data that cannot be read is not a site without accounts: the
	// page must not offer "this site is not set up yet".
	if err := s.auth.Health(); errors.Is(err, auth.ErrUnavailable) {
		return nil, err
	}
	out := publicJSON{
		Initialised: s.auth.Initialised(),
		Lang:        preferredLang(c.r.Header.Get("Accept-Language")),
	}
	for _, l := range i18n.Langs() {
		out.Langs = append(out.Langs, string(l))
	}
	return out, nil
}

// preferredLang picks the interface language from an Accept-Language
// header: the supported language with the highest weight, the first of
// them on a tie, Hungarian when none is asked for.
func preferredLang(header string) string {
	best, bestQ := string(i18n.Default), -1.0
	for i, part := range strings.Split(header, ",") {
		if i >= 16 {
			break
		}
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || f < 0 || f > 1 {
				continue
			}
			q = f
		}
		primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		for _, l := range i18n.Langs() {
			if primary == string(l) && q > 0 && q > bestQ {
				best, bestQ = string(l), q
			}
		}
	}
	return best
}

// --- POST /api/join --------------------------------------------------------------

type joinInput struct {
	// Token is what the join page read from the fragment of the invite
	// link. It travels in the body, never in a URL.
	Token string `json:"token"`
}

// joinJSON is the answer to a press of the join button. Every outcome is a
// 200: an invite that no longer works is an answer the page shows, not a
// failure of the request.
type joinJSON struct {
	// Outcome: "ok", "unknown", "expired", "disabled" or "device-limit".
	Outcome string `json:"outcome"`
	// Me is set for "ok": what GET /api/me would answer now.
	Me *meJSON `json:"me,omitempty"`
	// Name and Contact are set for "expired" and "device-limit" only: the
	// invited person's display name for the greeting, and whom to call
	// (when the administrators have said so).
	Name    string        `json:"name,omitempty"`
	Contact *auth.Contact `json:"contact,omitempty"`
}

func (s *Server) apiJoin(c *call, in *joinInput) (any, error) {
	res, err := s.auth.Redeem(auth.RedeemInput{
		Token:     in.Token,
		UserAgent: c.r.UserAgent(),
		Current:   c.token,
	})
	if err != nil {
		return nil, err
	}
	out := joinJSON{Outcome: string(res.Outcome)}
	switch res.Outcome {
	case auth.RedeemOK:
		if res.Token != "" {
			s.setSessionCookie(c.w, res.Token, res.Identity.Expires)
		}
		me := s.me(res.Identity)
		out.Me = &me
	case auth.RedeemExpired, auth.RedeemDeviceLimit:
		out.Name = res.Name
		if contact := s.auth.Contact(); !contact.IsZero() {
			out.Contact = &contact
		}
	}
	return out, nil
}

// --- GET /api/me, POST /api/me, POST /api/signout --------------------------------

// selfJSON is an account as its own member sees it.
type selfJSON struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Role     auth.Role `json:"role"`
	Lang     string    `json:"lang"`
	TextSize string    `json:"textSize"`
}

type deviceJSON struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"lastSeen"`
	// Current marks the device the request comes from (in lists).
	Current bool `json:"current,omitempty"`
}

// stepUpJSON is the state of the admin window of this device.
type stepUpJSON struct {
	// Active: admin actions are unlocked on this device.
	Active bool `json:"active"`
	// Until is when the window closes, Remaining the same in seconds from
	// now by the server's clock; both absent when it is not open.
	Until     *time.Time `json:"until,omitempty"`
	Remaining int        `json:"remaining,omitempty"`
	// HasPassword: the account has an admin password. An administrator
	// without one sets it first (POST /api/admin/stepup/password).
	HasPassword bool `json:"hasPassword"`
	// CanSetPassword: this device may set the account's first admin
	// password. Only present (true) for an administrator without a
	// password on a device that signed in with the invite issued for it,
	// in the 24 hours after that invite's first use. Without it the
	// device has to ask for a new invite (403 fresh-link-required).
	CanSetPassword bool `json:"canSetPassword,omitempty"`
}

type treeStateJSON struct {
	// State: "ready", "empty" (offer "start with yourself" or an import)
	// or "needs-admin" (read-only until an administrator has repaired it).
	State string `json:"state"`
	Rev   int64  `json:"rev"`
}

type meJSON struct {
	Account selfJSON `json:"account"`
	// Person is the id of the person in the tree this account is, null
	// when the account is not linked or the person is not in the tree.
	Person *string       `json:"person"`
	Device deviceJSON    `json:"device"`
	StepUp stepUpJSON    `json:"stepUp"`
	Tree   treeStateJSON `json:"tree"`
	// UnreadNotices is the number on the administrators' banner; absent
	// for everybody else.
	UnreadNotices *int `json:"unreadNotices,omitempty"`
}

func (s *Server) stepUpState(id *auth.Identity) stepUpJSON {
	out := stepUpJSON{HasPassword: id.HasPassword, CanSetPassword: id.CanSetPassword}
	if id.StepUp() {
		until := id.StepUpUntil.UTC()
		if left := until.Sub(s.now()); left > 0 {
			out.Active, out.Until = true, &until
			out.Remaining = int((left + time.Second - 1) / time.Second)
		}
	}
	return out
}

// me builds the answer of GET /api/me for an identity.
func (s *Server) me(id *auth.Identity) meJSON {
	acc := id.Account
	st := s.tree.Status()
	out := meJSON{
		Account: selfJSON{ID: acc.ID, Name: acc.Name, Role: acc.Role, Lang: acc.Lang, TextSize: acc.TextSize},
		Person:  s.personOf(acc.PersonUID),
		Device:  deviceJSON{ID: id.Device.ID, Label: id.Device.Label, Created: id.Device.Created, LastSeen: id.Device.LastSeen},
		StepUp:  s.stepUpState(id),
		Tree:    treeStateJSON{State: string(st.State), Rev: st.Rev},
	}
	if acc.Role == auth.RoleAdmin {
		n := s.auth.UnreadNotices()
		out.UnreadNotices = &n
	}
	return out
}

// personOf resolves an account's link to a person (a _UID value) to the
// person's id in the tree as it is now.
func (s *Server) personOf(uid string) *string {
	if uid == "" {
		return nil
	}
	id, ok := s.tree.PersonByUID(uid)
	if !ok {
		return nil
	}
	return &id
}

func (s *Server) apiMe(c *call) (any, error) {
	return s.me(c.id), nil
}

type preferencesInput struct {
	Lang     *string `json:"lang"`
	TextSize *string `json:"textSize"`
}

func (s *Server) apiSetPreferences(c *call, in *preferencesInput) (any, error) {
	acc, err := s.auth.SetPreferences(c.id.Actor(), auth.Preferences{Lang: in.Lang, TextSize: in.TextSize})
	if err != nil {
		return nil, err
	}
	c.id.Account = acc
	return s.me(c.id), nil
}

type noInput struct{}

type okJSON struct {
	OK bool `json:"ok"`
}

func (s *Server) apiSignOut(c *call, _ *noInput) (any, error) {
	// The device is signed out even when that cannot be written to disk;
	// the cookie goes either way.
	err := s.auth.SignOut(c.token)
	clearSessionCookie(c.w)
	if err != nil {
		return nil, err
	}
	return okJSON{OK: true}, nil
}
