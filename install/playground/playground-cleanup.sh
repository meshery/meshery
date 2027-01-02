#!/bin/bash
#TODO: Make the cleanup smarter than basic namespace deletion
#Script is placed in /root directory in VM.

# Namespaces preserved by the nightly reset. ci-runners, arc-systems, and dev-pods
# host CI runners and dev pods, not playground workloads - do not remove them.
valid_namespaces=("kube-system" "default" "monitoring" "kube-flannel" "kube-node-lease" "kube-public" "meshery" "metallb-system" "projectcontour" "ingress-nginx" "cloud" "postgres" "staging-fullstack" "cnpg" "cnpg-system" "cnpg-postgres" "local-path-storage" "cert-manager" "dev" "discourse" "playground-sandbox" "staging" "ci-runners" "arc-systems" "dev-pods")

for ns in $(kubectl get ns -o jsonpath="{.items[*].metadata.name}"); 
do
    if [[ ! " ${valid_namespaces[*]} " =~ [[:space:]]${ns}[[:space:]] ]]; then
        echo "Deleting all resources in namespace $ns"
        kubectl delete all --all -n "$ns"
        echo "Deleting namespace $ns"
        timeout 1m kubectl delete ns "$ns"

        ns_status=$(kubectl get namespace "$ns" -o jsonpath='{.status.phase}' --ignore-not-found)
        # Check if the namespace is in the "Terminating" state
        if [ "$ns_status" == "Terminating" ]; then
            echo "Namespace $ns is stuck in 'Terminating' state. Patching finalizers field..."
            # Patch finalizers field
            kubectl get namespace "$ns" -o json | tr -d "\n" | sed "s/\"finalizers\": \[[^]]\+\]/\"finalizers\": []/" | kubectl replace --raw "/api/v1/namespaces/$ns/finalize" -f -
        fi
    fi
done

# Remove finished and failed pods from the protected namespaces. Keep Running
# pods and Pending ones: a pod whose containers are still being created
# (kubectl shows "ContainerCreating") or whose image is still pulling is in
# phase Pending. ContainerCreating is a container waiting reason, not a pod
# phase, so it never matches status.phase.
for ns in "${valid_namespaces[@]}";
do
    kubectl delete pods -n "$ns" \
    --field-selector="status.phase!=Running,status.phase!=Pending"
done

# remove mutatingwebhookconfigurations
for mwh in $(kubectl get mutatingwebhookconfigurations -o jsonpath="{.items[*].metadata.name}");
do
    if [[ "$mwh" == "consul-consul-connect-injector" ]];then
        echo "Deleting mutatingwebhookconfigurations $mwh"
        kubectl delete mutatingwebhookconfigurations "$mwh"
    fi
done
