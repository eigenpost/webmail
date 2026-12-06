// Package imap wraps go-imap for Eigenpost's mail protocol access.
//
// It exposes Engine (a Session implementation) for live folder listing,
// message summary listing, and streamed body-part fetch, with no local
// database of mail content — the IMAP server is the sole source of truth.
package imap
