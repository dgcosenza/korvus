package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"slices"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

var exceptionSecretTypes = []string{
	`helm.sh/release.v1`,
	`kubernetes.io/dockerconfigjson`,
	`kubernetes.io/dockercfg`,
	`kubernetes.io/service-account-token`,
}

//go:embed exceptions/secrets/secrets.json
var secretsConfig []byte

func retrieveIngressTLS(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	secretNames := make([]string, 0)
	ingressList, err := listIngresses(ctx, clientset, namespace, "")
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve Ingress resources: %w", err)
	}

	for _, ingress := range ingressList.Items {
		for _, tls := range ingress.Spec.TLS {
			if tls.SecretName != "" {
				secretNames = append(secretNames, tls.SecretName)
			}
		}
	}

	return secretNames, nil
}

// retrievePersistentVolumeSecrets returns, by namespace, the Secrets that CSI
// PersistentVolumes reference for their mount, stage, publish or expand calls.
// Without RBAC access to PersistentVolumes no references are returned.
func retrievePersistentVolumeSecrets(ctx context.Context, clientset kubernetes.Interface) (map[string][]string, error) {
	pvs, err := listPersistentVolumes(ctx, clientset, "")
	if err != nil {
		if apierrors.IsForbidden(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to retrieve PersistentVolumes: %w", err)
	}

	secretNames := make(map[string][]string)
	for _, pv := range pvs.Items {
		csi := pv.Spec.CSI
		if csi == nil {
			continue
		}
		for _, ref := range []*corev1.SecretReference{
			csi.ControllerPublishSecretRef,
			csi.NodeStageSecretRef,
			csi.NodePublishSecretRef,
			csi.ControllerExpandSecretRef,
			csi.NodeExpandSecretRef,
		} {
			if ref != nil && ref.Name != "" && ref.Namespace != "" {
				secretNames[ref.Namespace] = append(secretNames[ref.Namespace], ref.Name)
			}
		}
	}
	return secretNames, nil
}

func persistentVolumeSecretsOnce(ctx context.Context, clientset kubernetes.Interface) func() (map[string][]string, error) {
	return sync.OnceValues(func() (map[string][]string, error) {
		return retrievePersistentVolumeSecrets(ctx, clientset)
	})
}

func retrieveUsedSecret(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, []string, []string, []string, []string, []string, error) {
	var envSecrets []string
	var envSecrets2 []string
	var volumeSecrets []string
	var pullSecrets []string
	var initContainerEnvSecrets []string

	pods, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}

	for _, pod := range pods.Items {
		for _, container := range pod.Spec.Containers {
			for _, env := range container.Env {
				if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
					envSecrets = append(envSecrets, env.ValueFrom.SecretKeyRef.Name)
				}
			}
			for _, envFrom := range container.EnvFrom {
				if envFrom.SecretRef != nil {
					envSecrets2 = append(envSecrets2, envFrom.SecretRef.Name)
				}
			}
		}

		for _, initContainer := range pod.Spec.InitContainers {
			for _, env := range initContainer.Env {
				if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
					initContainerEnvSecrets = append(initContainerEnvSecrets, env.ValueFrom.SecretKeyRef.Name)
				}
			}
			for _, envFrom := range initContainer.EnvFrom {
				if envFrom.SecretRef != nil {
					initContainerEnvSecrets = append(initContainerEnvSecrets, envFrom.SecretRef.Name)
				}
			}
		}

		for _, container := range pod.Spec.EphemeralContainers {
			for _, env := range container.Env {
				if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
					envSecrets = append(envSecrets, env.ValueFrom.SecretKeyRef.Name)
				}
			}
			for _, envFrom := range container.EnvFrom {
				if envFrom.SecretRef != nil {
					envSecrets2 = append(envSecrets2, envFrom.SecretRef.Name)
				}
			}
		}

		for _, volume := range pod.Spec.Volumes {
			if volume.Secret != nil {
				volumeSecrets = append(volumeSecrets, volume.Secret.SecretName)
			}
			if volume.CSI != nil && volume.CSI.NodePublishSecretRef != nil {
				volumeSecrets = append(volumeSecrets, volume.CSI.NodePublishSecretRef.Name)
			}
			if volume.Projected != nil && volume.Projected.Sources != nil {
				for _, projectedResource := range volume.Projected.Sources {
					if projectedResource.Secret != nil {
						volumeSecrets = append(volumeSecrets, projectedResource.Secret.Name)
					}
				}
			}
		}

		for _, secret := range pod.Spec.ImagePullSecrets {
			pullSecrets = append(pullSecrets, secret.Name)
		}
	}

	tlsSecrets, err := retrieveIngressTLS(ctx, clientset, namespace)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}

	return envSecrets, envSecrets2, volumeSecrets, initContainerEnvSecrets, pullSecrets, tlsSecrets, nil
}

func retrieveSecretNames(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options) ([]string, []ResourceInfo, error) {
	secrets, err := clientset.CoreV1().Secrets(namespace).List(filterOpts.RequestContext(), metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, nil, err
	}

	var unusedSecretNames []ResourceInfo
	names := make([]string, 0, len(secrets.Items))
	for i := range secrets.Items {
		secret := &secrets.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(secret.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(secret, filterOpts); pass {
			continue
		}

		if CheckFinalizers(secret.Finalizers, secret.DeletionTimestamp) {
			unusedSecretNames = append(unusedSecretNames, ResourceInfo{Name: secret.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(secret) {
			unusedSecretNames = append(unusedSecretNames, ResourceInfo{Name: secret.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.Secrets.Match(secret.Name, secret.Namespace) {
			continue
		}

		if !slices.Contains(exceptionSecretTypes, string(secret.Type)) {
			names = append(names, secret.Name)
		}
	}
	return names, unusedSecretNames, nil
}

func processNamespaceSecret(clientset kubernetes.Interface, namespace string, pvSecrets []string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	envSecrets, envSecrets2, volumeSecrets, initContainerEnvSecrets, pullSecrets, tlsSecrets, err := retrieveUsedSecret(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	secretNames, unusedSecretNames, err := retrieveSecretNames(clientset, namespace, filterOpts)
	if err != nil {
		return nil, err
	}

	usedSecrets := make([]string, 0, len(envSecrets)+len(envSecrets2)+len(volumeSecrets)+len(pullSecrets)+len(tlsSecrets)+len(initContainerEnvSecrets)+len(pvSecrets))
	usedSecrets = append(usedSecrets, envSecrets...)
	usedSecrets = append(usedSecrets, envSecrets2...)
	usedSecrets = append(usedSecrets, volumeSecrets...)
	usedSecrets = append(usedSecrets, pullSecrets...)
	usedSecrets = append(usedSecrets, tlsSecrets...)
	usedSecrets = append(usedSecrets, initContainerEnvSecrets...)
	usedSecrets = append(usedSecrets, pvSecrets...)

	var diff []ResourceInfo

	for _, name := range CalculateResourceDifference(usedSecrets, secretNames) {
		diff = append(diff, ResourceInfo{Name: name, Reason: "Secret is not used in any pod, container, or ingress"})
	}

	diff = append(diff, unusedSecretNames...)

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(ctx, diff, clientset, namespace, "Secret", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Secret %s in namespace %s: %v\n", diff, namespace, err)
		}
	}
	return diff, nil
}

func GetUnusedSecrets(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	pvSecrets, err := retrievePersistentVolumeSecrets(scanOpts.RequestContext(), clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceSecret(clientset, namespace, pvSecrets[namespace], scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Secret"] = diff
		case "resource":
			appendResources(resources, "Secret", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
