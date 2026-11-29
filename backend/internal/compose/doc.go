// Package compose turns what someone wrote into the stored message a mail
// server keeps: the checks on recipients and threading headers, and the
// raw MIME with its Message-ID. It sits outside the REST handlers because
// two callers need the same result: the app's drafts and the drafts an
// assistant writes. A draft made either way must be the same message, so
// neither side gets its own copy of these rules.
//
// The MIME writer itself is the smtp package's; this package decides what
// goes into it.
package compose
