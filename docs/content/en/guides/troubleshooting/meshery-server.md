---
title: Troubleshooting Errors while running Meshery
description: Troubleshoot errors from mesheryctl system start and from running Meshery Server locally with make server.
aliases: 
- /guides/troubleshooting/running
categories: [troubleshooting]
---

## Start by finding the startup error

The right place to look depends on how you started Meshery Server:

- **Started from source with `make server`:** Read the output in the terminal where you ran the command. Look for the first specific error; the final `make: ***` line usually only reports that the command failed.
- **Started with `mesheryctl system start`:** Run `mesheryctl system logs` to inspect Meshery's logs.
- **Running in Kubernetes:** The examples below use the default `meshery` namespace. Replace it with the namespace where you installed Meshery. Run `kubectl get pods -n meshery` to find the Meshery pod, then inspect its logs:

    ```bash
    kubectl logs -n meshery <pod-name> --all-containers=true
    ```

    Replace `<pod-name>` with a name from `kubectl get pods -n meshery`. If a container in the pod has restarted, select that container by name and add `--previous`:

    ```bash
    kubectl logs -n meshery <pod-name> -c <container-name> --previous
    ```

    To list the pod's container names, run:

    ```bash
    kubectl get pod <pod-name> -n meshery -o jsonpath='{.spec.containers[*].name}'
    ```

    Use `-c <container-name>` with `--previous` instead of `--all-containers=true`; some containers in a pod may not have a previous instance.

If a Kubernetes installation fails before Meshery starts, check whether `mesheryctl` can reach the cluster with `mesheryctl system check --preflight`. See [mesheryctl preflight checks]({{< ref "guides/troubleshooting/installation/index.md#mesheryctl-preflight-checks" >}}). For configuration-related errors, compare the settings you supplied with the [Meshery Server environment variables]({{< ref "installation/advanced/environment-variables.md" >}}).

## mesheryctl system start

On Kubernetes, `mesheryctl system start` leaves a `meshery` or `meshery-operator` Helm release that is already deployed as it is, says so, and installs only what is missing. It does not upgrade a running release; to change its version or values, run `mesheryctl system update`. A release whose latest revision failed is still installed again, and Helm's error is reported.

### Resources already exist and cannot be imported into the Helm release

**Error:**

```text
mesheryctl system start : : cannot start Meshery: rendered manifests contain a resource that already exists.
Unable to continue with install: ServiceAccount "meshery-operator" in namespace "meshery" exists and cannot
be imported into the current release: invalid ownership metadata; label validation error: missing key
"app.kubernetes.io/managed-by": must be set to "Helm"; annotation validation error: missing key
"meta.helm.sh/release-name": must be set to "meshery"; annotation validation error: missing key
"meta.helm.sh/release-namespace": must be set to "meshery"
```

**Cause:** Meshery resources from an earlier installation are still in the cluster, but Helm does not manage them, so the new Helm release cannot take them over.

**Fix:** Remove the leftover resources, then start Meshery again.

These steps delete the `meshery` namespace, including any PersistentVolumeClaim (PVC) in it. If you [enabled `persistence` with Helm]({{< ref "installation/kubernetes/helm.md#keeping-the-database-in-a-persistent-volume" >}}), that PVC holds Meshery's database, and `helm uninstall` leaves it behind. Check with `kubectl get pvc -n meshery`, and back up the volume first if you need the data.

1. Let `mesheryctl` remove every Meshery resource it finds, including cluster roles and cluster role bindings whose names contain `meshery`:

    ```bash
    mesheryctl system stop --force
    ```

2. If the error persists, find and delete the leftovers yourself. Check what the `meshery` namespace contains first (`kubectl get all -n meshery`), and delete it only if it holds nothing but Meshery. `mesheryctl system stop` deletes this namespace too unless you pass `--keep-namespace`.

    ```bash
    kubectl delete namespace meshery
    kubectl get clusterroles,clusterrolebindings -o name | grep meshery
    kubectl delete <each resource listed above>
    ```

3. Run `mesheryctl system start`.

_Issue reference: [meshery/meshery#4578](https://github.com/meshery/meshery/issues/4578)_

## make server

### Database migration errors

**Error:** Meshery Server exits during startup with a database error, for example:

```text
FATA[0000] constraints not implemented on sqlite, consider using DisableForeignKeyConstraintWhenMigrating
exit status 1
make: *** [Makefile: server] Error 1
```

**Cause:** Meshery Server keeps its local SQLite database in `~/.meshery/config` (the `USER_DATA_FOLDER` environment variable overrides this location). A database created by a different Meshery version can fail to migrate.

**Fix:**

1. Delete the local database file and its write-ahead log files. This removes your locally stored Meshery data but leaves the rest of the folder in place:

    ```bash
    DB_DIR="${USER_DATA_FOLDER:-$HOME/.meshery/config}"
    rm -f "$DB_DIR/mesherydb.sql" "$DB_DIR/mesherydb.sql-wal" "$DB_DIR/mesherydb.sql-shm"
    ```

2. Run `make server` again.

## Additional resources

- [Error Code Reference]({{< ref "reference/error-codes.md" >}})
