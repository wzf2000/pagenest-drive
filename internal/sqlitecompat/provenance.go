// Package sqlite is a narrow local fork of modernc.org/sqlite v1.30.0's
// top-level database/sql driver, not of its SQLite engine. All lib/ imports
// resolve to the unchanged module version pinned in this project's go.mod
// and go.sum. No engine source, generator, vendored tree, or new dependency
// is copied here. Original source headers and the full BSD LICENSE remain.
//
// Functional changes are limited to closing Rows before dropping them on
// query cancellation, rolling back an active transaction after failed Commit,
// and rejecting a connection whose Rollback fails. Registration uses the
// distinct ext_sqlite name; inventory's sqlite3 registration adds its existing
// foreign-key hook. All original optional driver interfaces are retained.
// No ResetSession or automatic SQL replay is introduced.
//
// Upstream file SHA-256 values before the mechanical package/import-comment
// changes and the narrow sqlite.go fixes:
//
// sqlite.go: a00a18e5ff7d8f6c6e0ba80b1a7a0f25e1a19d5d74b525848b27db5f16af0bf2
// sqlite_go18.go: 17553135b1fe9ee87566c45f6cf58aba6042d6a084c51701f2e5414b2febed27
// mutex.go: a35ec3aa1d40010e5031c5e861b4ffa4fd7b50162bea17640e2ccae787f1fefb
// bind_blob.go: 0362e67fc269700420cfeb23bde37adc5c2c840512ba6d6e8cc7f79dee09fb81
// bind_blob_musl.go: 4793fb6984732070cd70dae671fbfdf6d27c310b1780baef8438b30c09ccb62e
// nodmesg.go: a463819cb7b9878057b2a6373f5aad2440f8c2efefa656c1fb9ed78c71e91ed7
// dmesg.go: 18e00fdd900f0bb0e9bd277349c7f3669064619e6405bcc201179d68eac4b243
// rlimit.go: 34be060bdd2991d1534c2bf4c2df65733cfc3c7d3a7cc3078efe0f274473d38b
// norlimit.go: 9f4c73218e2ee7261a0e77a036e724a94605f0d330083499e877d741430850e2
// rulimit.go: 6528c8b341bfc99dfc31084fc1c21c3056f5bf29612f8ad9574b22aa2ea23566
// LICENSE: c6fe05491a60ae13bcd223088d2705e36dede24e5587226231d2459ada5c4822
package sqlite
