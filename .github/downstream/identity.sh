#!/usr/bin/env bash
# Commit and sign as the owner of the GPG key: import the key, unlock it, and
# make its first identity the git author and committer of this repository.
# GitHub verifies a signature when the committer e-mail is an identity of the key.
#
# Environment: GPG_PRIVATE_KEY, GPG_PASSPHRASE.
set -euo pipefail

for secret in GPG_PRIVATE_KEY GPG_PASSPHRASE; do
  if [[ -z ${!secret:-} ]]; then
    echo "::error::the $secret secret is missing"
    exit 1
  fi
done

echo "$GPG_PRIVATE_KEY" | gpg --batch --quiet --import
# unlock the key once, the agent keeps the passphrase for the signatures
echo test | gpg --batch --yes --passphrase "$GPG_PASSPHRASE" --pinentry-mode loopback --sign >/dev/null

uid=$(gpg --list-secret-keys --with-colons | awk -F: '/^uid/{print $10; exit}')
git config user.signingkey "$(gpg --list-secret-keys --with-colons | awk -F: '/^sec/{print $5; exit}')"
git config user.name "${uid% <*}"
git config user.email "$(sed -E 's/.*<(.*)>/\1/' <<<"$uid")"
