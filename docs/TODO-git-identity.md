# TODO: Propagate Git Identity into Agent Containers

## Problem

Agent containers have no git identity configured (`user.name` / `user.email`).
This means `git commit` inside the container fails with "Author identity unknown"
unless the caller manually passes `-c user.email=... -c user.name=...`.

## Solution

Copy git identity from the host into the container at startup, similar to how
`CopyClaudeDir` provisions Claude credentials.

## Approach

In `ProvisionKeychainCredentials` or a new `ProvisionGitIdentity` step in
`RunCommand` (`internal/cmd/run.go`):

1. Read `user.name` and `user.email` from host git config:
   ```
   git config --global user.name
   git config --global user.email
   ```
2. If both are present, inject them into the container:
   ```
   docker exec <name> git config --global user.name "<name>"
   docker exec <name> git config --global user.email "<email>"
   ```

## Notes

- Should be non-fatal if host has no git identity set (just skip)
- Could also be extended to copy `user.signingkey` and `gpg.program` for
  signed commits
- Alternative: mount `~/.gitconfig` read-only into the container, but that
  exposes more host config than necessary
