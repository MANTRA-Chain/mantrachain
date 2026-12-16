// Package types holds the message types of the interchain security provider
// module, removed in v8.11.0, so that the proposals and transactions in state
// that carry them still decode.
//
// The *.pb.go files are copied from github.com/cosmos/interchain-security/v7
// v7.0.0-20260619143213-f6165bcb1b87 x/ccv/provider/types, with the
// ccv imports rewritten; the module itself imports x/params, which
// cosmos-sdk v0.55 removed, so it no longer builds.
package types
