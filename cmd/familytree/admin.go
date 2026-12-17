package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"familytree/internal/config"
	"familytree/internal/control"
)

const adminUsage = `familytree admin - tasks for whoever runs the server

They talk to the RUNNING server over its control socket, so they are run
inside the server's container, as the server's user:

  docker compose exec familytree /familytree admin invite

Usage:
  familytree admin invite [--account ID] [--name NAME] [--lang hu|en]
      Print a fresh sign-in link for an administrator.
      On a new site it creates the first administrator account (--name is
      its display name, --lang its language). Otherwise the link is for the
      only administrator, or for the one named with --account. Earlier
      links of that account stop working; signed-in devices stay signed in.

  familytree admin family-link --account ID
      Print a fresh sign-in link for a member of the family who is not an
      administrator (an editor or a viewer), for when nobody can get into
      the admin area. It works for 180 days, on several devices, however
      often it is opened. Earlier links of that account stop working;
      signed-in devices stay signed in. Whoever has the link can sign in
      as that person, with that person's rights: send it to them alone.
      "familytree admin list --all" shows the account ids.

  familytree admin list [--all]
      List the administrators by account id and display name.
      --all lists every account.

  familytree admin reset-password --account ID
      Remove a forgotten admin password. The account is signed out on all
      its devices and a fresh sign-in link is printed; whoever opens it
      sets the new password.

The link is printed alone on standard output; everything else goes to
standard error.
`

// adminTimeout bounds one command. The server answers in milliseconds.
const adminTimeout = 20 * time.Second

// admin is "familytree admin ...".
func admin(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, adminUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, adminUsage)
		return exitOK
	case "invite", "family-link", "list", "reset-password":
	default:
		fmt.Fprintf(stderr, "familytree admin: unknown command %q\n\n%s", sub, adminUsage)
		return exitUsage
	}

	fs := flag.NewFlagSet("familytree admin "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var account, name, lang string
	var all bool
	switch sub {
	case "invite":
		fs.StringVar(&account, "account", "", "")
		fs.StringVar(&name, "name", "", "")
		fs.StringVar(&lang, "lang", "", "")
	case "list":
		fs.BoolVar(&all, "all", false, "")
	case "reset-password", "family-link":
		fs.StringVar(&account, "account", "", "")
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, adminUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "familytree admin %s: %v\n\n%s", sub, err, adminUsage)
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "familytree admin %s: unexpected argument %q\n\n%s", sub, fs.Arg(0), adminUsage)
		return exitUsage
	}
	if sub == "reset-password" && account == "" {
		fmt.Fprintf(stderr, "familytree admin reset-password: say whose password with --account ID "+
			"(\"familytree admin list\" shows the ids)\n")
		return exitUsage
	}
	if sub == "family-link" && account == "" {
		fmt.Fprintf(stderr, "familytree admin family-link: say for whom with --account ID "+
			"(\"familytree admin list --all\" shows the ids)\n")
		return exitUsage
	}

	socket, err := config.ControlSocket(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "familytree admin: invalid configuration:", err)
		return exitFailed
	}
	client := control.Client{Socket: socket}
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	switch sub {
	case "invite":
		res, err := client.Invite(ctx, control.InviteRequest{Account: account, Name: name, Lang: lang})
		if err != nil {
			return adminFailed(stderr, sub, account, err)
		}
		printInvite(stdout, stderr, res, name != "" || lang != "")
	case "family-link":
		res, err := client.FamilyLink(ctx, control.FamilyLinkRequest{Account: account})
		if err != nil {
			return adminFailed(stderr, sub, account, err)
		}
		printFamilyLink(stdout, stderr, res)
	case "list":
		list, err := client.Accounts(ctx)
		if err != nil {
			return adminFailed(stderr, sub, account, err)
		}
		printAccounts(stdout, stderr, list, all)
	case "reset-password":
		res, err := client.ResetPassword(ctx, control.ResetRequest{Account: account})
		if err != nil {
			return adminFailed(stderr, sub, account, err)
		}
		printReset(stdout, stderr, res)
	}
	return exitOK
}

// The link stands alone on standard output, so that a script can take it
// with $(...) and a person can copy the line; the explanation goes to
// standard error. The link is printed last. The explanation does not rely on
// that: through "docker exec" without a terminal the two streams reach the
// screen in either order.

func printInvite(stdout, stderr io.Writer, res control.InviteResult, gaveNameOrLang bool) {
	switch {
	case res.Created:
		fmt.Fprintf(stderr, "This is a new site. The first administrator account has been created:\n\n  %s  %s\n",
			res.Account.ID, printable(res.Account.Name))
	case res.Promoted:
		fmt.Fprintf(stderr, "The site had no administrator who could sign in. This account is now an administrator:\n\n  %s  %s\n",
			res.Account.ID, printable(res.Account.Name))
	default:
		fmt.Fprintf(stderr, "A fresh sign-in link for the administrator:\n\n  %s  %s\n\n", res.Account.ID, printable(res.Account.Name))
		fmt.Fprintln(stderr, "Earlier links of this account no longer work. Devices that are signed in stay signed in.")
		if gaveNameOrLang {
			fmt.Fprintln(stderr, "(--name and --lang are used only when the first administrator is created; they were ignored.)")
		}
	}
	after := ""
	if !res.Account.HasPassword {
		after = "After signing in, the site asks this administrator to set the admin password (15 characters or more)."
	}
	printLink(stdout, stderr, res.Link, res.Expires, after)
}

func printReset(stdout, stderr io.Writer, res control.ResetResult) {
	if res.HadPassword {
		fmt.Fprintf(stderr, "The admin password of this administrator has been removed:\n\n  %s  %s\n\n", res.Account.ID, printable(res.Account.Name))
	} else {
		fmt.Fprintf(stderr, "This administrator had no admin password set:\n\n  %s  %s\n\n", res.Account.ID, printable(res.Account.Name))
	}
	fmt.Fprintf(stderr, "Devices signed out: %d. Earlier links of this account no longer work.\n", res.SignedOut)
	printLink(stdout, stderr, res.Link, res.Expires,
		"After signing in, the site asks for a new admin password (15 characters or more).")
}

func printFamilyLink(stdout, stderr io.Writer, res control.FamilyLinkResult) {
	fmt.Fprintf(stderr, "A fresh sign-in link for:\n\n  %s  %s  (%s)\n\n", res.Account.ID, printable(res.Account.Name), printable(res.Account.Role))
	fmt.Fprintln(stderr, "Earlier links of this account no longer work. Devices that are signed in stay signed in.")
	fmt.Fprintln(stderr, "\nThe line that starts with https:// is the sign-in link. Send it to this person alone.")
	fmt.Fprint(stderr, "It works")
	if !res.Expires.IsZero() {
		fmt.Fprintf(stderr, " until %s", res.Expires.UTC().Format("2006-01-02 15:04 UTC"))
	}
	fmt.Fprintln(stderr, ", on several devices, however often it is opened;")
	fmt.Fprintln(stderr, "it ends when a new link is made for this account or an administrator ends it in the admin area.")
	fmt.Fprintln(stderr, "Whoever has the link can sign in as this person, with this person's rights: pass it on privately.")
	fmt.Fprintln(stderr)
	fmt.Fprintln(stdout, res.Link)
}

func printLink(stdout, stderr io.Writer, link string, expires time.Time, after string) {
	fmt.Fprint(stderr, "\nThe line that starts with https:// is the sign-in link. Open it on the administrator's own device")
	if !expires.IsZero() {
		fmt.Fprintf(stderr, "\nby %s", expires.UTC().Format("2006-01-02 15:04 UTC"))
	}
	fmt.Fprint(stderr, "; it signs in up to 3 devices within 24 hours of its first use.\n")
	fmt.Fprintln(stderr, "Whoever has the link is this administrator: pass it on privately, and nowhere it could be logged.")
	if after != "" {
		fmt.Fprintln(stderr, after)
	}
	fmt.Fprintln(stderr)
	fmt.Fprintln(stdout, link)
}

func printAccounts(stdout, stderr io.Writer, list control.Listing, all bool) {
	if len(list.Accounts) == 0 {
		fmt.Fprintln(stderr, "There are no accounts yet. \"familytree admin invite\" creates the first administrator.")
		return
	}
	shown := list.Accounts
	if !all {
		shown = nil
		for _, a := range list.Accounts {
			if a.Role == "admin" {
				shown = append(shown, a)
			}
		}
	}
	if len(shown) == 0 {
		fmt.Fprintln(stderr, "There is no administrator among the accounts. \"familytree admin list --all\" shows every account;")
		fmt.Fprintln(stderr, "\"familytree admin invite --account ID\" makes one of them the administrator.")
		return
	}
	writeAccounts(stdout, shown)
}

// writeAccounts prints accounts as a table: id, name, and what an operator
// needs to tell them apart.
func writeAccounts(w io.Writer, accounts []control.Account) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ACCOUNT\tNAME\tROLE\tSTATE\tADMIN PASSWORD\tDEVICES\tLAST SEEN")
	for _, a := range accounts {
		state := "enabled"
		if a.Disabled {
			state = "disabled"
		}
		password := "-"
		if a.Role == "admin" {
			password = "not set"
			if a.HasPassword {
				password = "set"
			}
		}
		seen := "never"
		if !a.LastSeen.IsZero() {
			seen = a.LastSeen.UTC().Format("2006-01-02 15:04 UTC")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", a.ID, printable(a.Name), printable(a.Role), state, password, a.Devices, seen)
	}
	_ = tw.Flush()
}

// adminFailed says why a command did not work, in words an operator can act
// on, and returns the exit status.
func adminFailed(stderr io.Writer, sub, account string, err error) int {
	say := func(format string, a ...any) {
		fmt.Fprintf(stderr, "familytree admin %s: %s\n", sub, fmt.Sprintf(format, a...))
	}
	var ce *control.Error
	switch {
	case errors.Is(err, control.ErrNotRunning):
		say("the server is not running here: nothing answers on its control socket.\n"+
			"Run the command inside the server's container:\n\n"+
			"  docker compose exec familytree /familytree admin %s\n\n(%v)", sub, err)
	case errors.Is(err, control.ErrNotAllowed):
		say("this user may not use the server's control socket.\n"+
			"Run the command as the server's own user: no -u/--user option for \"docker compose exec\".\n(%v)", err)
	case !errors.As(err, &ce):
		say("%v", err)
	default:
		switch ce.Code {
		case control.CodeChooseAccount:
			say("there are several administrators. Say which one with --account ID:\n")
			writeAccounts(stderr, ce.Accounts)
			return exitUsage
		case control.CodeNoAdmin:
			say("the site has accounts but no administrator who can sign in.\n" +
				"Say which account is to be the administrator with --account ID (it is enabled and made an administrator):\n")
			writeAccounts(stderr, ce.Accounts)
			return exitUsage
		case control.CodeNoAccounts:
			say("there are no accounts yet. Run \"familytree admin invite\" without --account to create the first administrator.")
		case control.CodeNotFound, control.CodeDisabled:
			if sub == "family-link" {
				if ce.Code == control.CodeNotFound {
					say("there is no account %s.", quoteID(account))
				} else {
					say("account %s is disabled. An administrator can enable it in the admin area.", quoteID(account))
				}
				familyAccounts(stderr, ce.Accounts)
				break
			}
			if ce.Code == control.CodeNotFound {
				say("there is no account %s. \"familytree admin list\" shows the administrators.", quoteID(account))
			} else {
				say("account %s is disabled. Another administrator can enable it in the admin area; "+
					"\"familytree admin list\" shows the administrators.", quoteID(account))
			}
		case control.CodeNotAdmin:
			say("account %s is not an administrator. \"familytree admin list\" shows the administrators.", quoteID(account))
		case control.CodeIsAdmin:
			// The server knows the id, so it is one of its own and safe to print.
			say("account %s is an administrator, and an administrator's link is made with\n\n"+
				"  familytree admin invite --account %s\n\n"+
				"(it waits 30 days for its first use and then signs in up to 3 devices within 24 hours).",
				quoteID(account), account)
		case control.CodeInvalidInput:
			switch ce.Field {
			case "name":
				say("--name must be 1 to 60 characters, without control characters.")
			case "lang":
				say("--lang must be hu or en.")
			default:
				say("the server refused the value of %q.", ce.Field)
			}
			return exitUsage
		case control.CodeUnavailable:
			say("the server could not read its account data when it started, and changes nothing until that is looked at.\n" +
				"The server log says which file and why (docker compose logs familytree); see docs/OPERATIONS.md.")
		case control.CodeStorageFull:
			say("the server could not write the change: the data folder is at its quota or the disk is nearly full.\n" +
				"Free some space and run the command again; see docs/OPERATIONS.md.")
		default:
			say("the server could not do it (%s). The server log has the reason (docker compose logs familytree).", ce.Code)
		}
	}
	return exitFailed
}

// familyAccounts lists the accounts a family link can be made for.
func familyAccounts(stderr io.Writer, accounts []control.Account) {
	if len(accounts) == 0 {
		fmt.Fprintln(stderr, "No account can have a family link: every enabled account is an administrator.")
		return
	}
	fmt.Fprintln(stderr, "These accounts can have a family link:")
	fmt.Fprintln(stderr)
	writeAccounts(stderr, accounts)
}

// quoteID shows an account id from the command line without letting odd
// characters through to the terminal.
func quoteID(id string) string {
	if len(id) > 40 {
		id = id[:40] + "..."
	}
	return fmt.Sprintf("%q", id)
}

// printable is a display name for the terminal. Names are stored without
// control characters; a state file somebody edited by hand must still not
// be able to send escape sequences to the operator's terminal.
func printable(name string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, name)
}
