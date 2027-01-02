# Cassandra StatefulSet

A three-node Apache Cassandra ring with a headless Service (`cassandra`) and a
StatefulSet that requests a 1Gi `ReadWriteOnce` volume for each pod. It is adapted from
the [kubernetes/examples `databases/cassandra`](https://github.com/kubernetes/examples/tree/master/databases/cassandra)
example.

## Changes from the upstream example

- **No bundled StorageClass.** Upstream ships a `fast` StorageClass that uses the
  minikube-only `k8s.io/minikube-hostpath` provisioner, so the PVCs stay `Pending` on
  other clusters. This design removes it, and the volume claims use the cluster's
  default StorageClass.
- **No `CASSANDRA_SEED_PROVIDER` override.** `cassandra.in.sh` resets `CLASSPATH`, so
  the image cannot load `io.k8s.cassandra.KubernetesSeedProvider` and Cassandra exits
  with a `ConfigurationException`. The default `SimpleSeedProvider` is used instead.
- **Namespace-independent seed.** Upstream hard-codes
  `cassandra-0.cassandra.default.svc.cluster.local`. This design reads the pod's
  namespace through the Downward API (`POD_NAMESPACE`) and builds
  `cassandra-0.cassandra.$(POD_NAMESPACE).svc.cluster.local`, so the design works in
  any namespace.

## Caveats

- **Default StorageClass required.** The volume claims name no StorageClass, so the
  cluster must have a default one.
- **amd64-only image.** `gcr.io/google-samples/cassandra:v14` is published for amd64
  only. On arm64 nodes it runs only under emulation, which is slow and uses more memory.
- **Memory.** Each pod requests and is limited to 1Gi (the JVM heap is 512M). On native
  amd64 kind, the peak memory use was 790–830 MiB per pod, inside the limit. Under
  arm64 emulation it exceeded 1Gi, and the pod was OOMKilled.
- **CPU.** Each pod requests 500m. On a two-vCPU node, the third pod can stay `Pending`.
- **Probes.** The readiness probe runs `/ready-probe.sh` and the liveness probe runs
  `nodetool status`, each with a five-second timeout. On slow or emulated nodes, the
  liveness probe can fail before JMX is up and restart the container (exit code 143),
  not just keep it unready.
