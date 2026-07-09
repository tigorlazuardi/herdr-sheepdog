// Package fakeherdr provides a minimal fake Unix-socket Herdr server for tests.
//
// Assumption: the real typed Herdr wire format is not finalized in this task, so
// the fake server speaks newline-delimited JSON frames. Each connection reads one
// JSON message per line, then lets the test-controlled handler decide whether to
// write a response, keep the connection open for subscription-style pushes, or
// close it. Later DAGs can adapt typed request and event structs without
// replacing the socket harness itself.
package fakeherdr
