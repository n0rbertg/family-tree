// Package control is the local control channel of the running server: what
// "familytree admin ..." talks to.
//
// The first administrator of a new site, and the way back in for an
// administrator who has lost every signed-in device or forgotten the admin
// password, cannot come through the website: nobody is signed in who could
// ask. They come from whoever can run a command inside the container:
//
//	docker compose exec familytree /familytree admin invite
//
// The command does not touch the state files. The server holds them in
// memory and is their only writer, so the command asks the server, over a
// unix socket, and the server does the work with auth.CLI() as the actor
// (auth.Service.Bootstrap, RecoveryInvite and friends; every one of them
// writes its audit entry).
//
// # Who can reach it
//
// Nobody but a process of the server's own user (or root) in the server's
// own container:
//
//   - It is a unix socket, never a TCP port. It is not a route of the
//     public router either: nginx, the published loopback port and
//     everything that goes through internal/httpd cannot get to it, with
//     or without the proxy secret.
//   - The socket is a file in a folder that the server creates for itself
//     alone (mode 0700, by default /tmp/familytree inside the container's
//     private tmpfs) and has mode 0600. A folder that belongs to somebody
//     else, is a symbolic link or lets others in is refused.
//   - Every connection is asked for its peer's user id (SO_PEERCRED);
//     anybody but the server's own user and root is hung up on.
//
// Whoever passes all three can read and replace the data folder anyway.
//
// # Start and stop
//
// Listen removes a socket that a killed server left behind, but only when
// it is a socket and nobody answers on it; a live server's socket and a
// file of any other kind are left alone and Listen fails. Serve removes the
// socket when its context ends.
//
// # The protocol
//
// HTTP/1.1 with JSON bodies, on a router of its own:
//
//	GET  /v1/accounts          Listing
//	POST /v1/invite            InviteRequest  -> InviteResult
//	POST /v1/reset-password    ResetRequest   -> ResetResult
//	GET  /v1/backup            -> a backup bundle (application/gzip; see internal/backup)
//	GET  /v1/backup/status     -> backup.Status
//	POST /v1/backup/record     RecordRequest  -> backup.Status
//
// The bundle is streamed: an error after its first byte cuts the
// connection, and the bundle the client has is incomplete (its manifest,
// the last entry, is missing), which "familytree backup" notices.
//
// Errors are {"error": Error} with a code and no prose; the command line
// has the words. Client is the other end. Both ends are always the same
// binary (the command runs inside the server's container), so the protocol
// has no compatibility story beyond its "/v1".
//
// The invite link in an answer is built from the configured public URL
// (FT_PUBLIC_URL), never from anything a request says. Tokens and display
// names travel in bodies only and are never logged; the log lines of this
// package carry account ids and counts.
package control
