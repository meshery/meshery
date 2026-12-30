#!/usr/bin/env bash

set -eu

## Expected variables to be defined
# NAMESPACE
# DEPLOYMENT
# REMOTE_PATH
# LOCAL_PATH

# A failed export must leave no fixture from an earlier run.
rm -f -- "$LOCAL_PATH"

pods=$(kubectl get pods -n "$NAMESPACE" -l app.kubernetes.io/name="$DEPLOYMENT" -o jsonpath="{.items[*].metadata.name}")
POD=${pods%% *}
if [ -z "$POD" ]; then
  echo "No pod found for deployment $DEPLOYMENT in namespace $NAMESPACE" >&2
  exit 1
fi

snapshot=$(mktemp -- "${LOCAL_PATH}.XXXXXXXXXX")
trap 'rm -f -- "$snapshot"' EXIT

# Use SQLite in the pod so the reader sees the live WAL. Without a TTY,
# kubectl streams the completed snapshot as binary stdout.
kubectl exec -n "$NAMESPACE" "$POD" -c meshery -i -- sh -es -- "$REMOTE_PATH" > "$snapshot" <<'REMOTE'
snapshot_dir=$(mktemp -d /tmp/meshery-snapshot.XXXXXXXXXX)
trap 'rm -rf -- "$snapshot_dir"' EXIT
sqlite3 -batch -bail -init /dev/null -readonly -cmd '.timeout 10000' \
  "$1" "VACUUM INTO '$snapshot_dir/mesherydb.sql'"
cat "$snapshot_dir/mesherydb.sql"
REMOTE

if [ ! -s "$snapshot" ]; then
  echo "SQLite snapshot export from $NAMESPACE/$POD was empty" >&2
  exit 1
fi
mv -f -- "$snapshot" "$LOCAL_PATH"
