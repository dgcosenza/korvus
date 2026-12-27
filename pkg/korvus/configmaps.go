package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/configmaps/configmaps.json
var configMapsConfig []byte

func retrieveUsedCM(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, []string, []string, []string, error) {
	var volumesCM []string
	var envCM []string
	var envFromCM []string
	var envFromInitContainerCM []string

	pods, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return nil, nil, nil, nil, err
	}

	for _, pod := range pods.Items {
		for _, volume := range pod.Spec.Volumes {
			if volume.ConfigMap != nil {
				volumesCM = append(volumesCM, volume.ConfigMap.Name)
			}
			if volume.Projected != nil {
				for _, source := range volume.Projected.Sources {
					if source.ConfigMap != nil {
						volumesCM = append(volumesCM, source.ConfigMap.Name)
					}
				}
			}
		}
		for _, container := range pod.Spec.Containers {
			for _, env := range container.Env {
				if env.ValueFrom != nil && env.ValueFrom.ConfigMapKeyRef != nil {
					envCM = append(envCM, env.ValueFrom.ConfigMapKeyRef.Name)
				}
			}
			for _, envFrom := range container.EnvFrom {
				if envFrom.ConfigMapRef != nil {
					envFromCM = append(envFromCM, envFrom.ConfigMapRef.Name)
				}
			}
		}
		for _, initContainer := range pod.Spec.InitContainers {
			for _, env := range initContainer.Env {
				if env.ValueFrom != nil && env.ValueFrom.ConfigMapKeyRef != nil {
					envFromInitContainerCM = append(envFromInitContainerCM, env.ValueFrom.ConfigMapKeyRef.Name)
				}
			}
			for _, envFrom := range initContainer.EnvFrom {
				if envFrom.ConfigMapRef != nil {
					envFromInitContainerCM = append(envFromInitContainerCM, envFrom.ConfigMapRef.Name)
				}
			}
		}
		for _, container := range pod.Spec.EphemeralContainers {
			for _, env := range container.Env {
				if env.ValueFrom != nil && env.ValueFrom.ConfigMapKeyRef != nil {
					envCM = append(envCM, env.ValueFrom.ConfigMapKeyRef.Name)
				}
			}
			for _, envFrom := range container.EnvFrom {
				if envFrom.ConfigMapRef != nil {
					envFromCM = append(envFromCM, envFrom.ConfigMapRef.Name)
				}
			}
		}
	}

	return volumesCM, envCM, envFromCM, envFromInitContainerCM, nil
}

func retrieveConfigMapNames(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options) ([]string, []ResourceInfo, error) {
	configmaps, err := clientset.CoreV1().ConfigMaps(namespace).List(filterOpts.RequestContext(), metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, nil, err
	}

	var unusedConfigmapNames []ResourceInfo
	names := make([]string, 0, len(configmaps.Items))

	for i := range configmaps.Items {
		configmap := &configmaps.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(configmap.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(configmap, filterOpts); pass {
			continue
		}

		if CheckFinalizers(configmap.Finalizers, configmap.DeletionTimestamp) {
			unusedConfigmapNames = append(unusedConfigmapNames, ResourceInfo{Name: configmap.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(configmap) {
			unusedConfigmapNames = append(unusedConfigmapNames, ResourceInfo{Name: configmap.Name, Reason: "Marked with unused label"})
			continue
		}

		names = append(names, configmap.Name)
	}
	return names, unusedConfigmapNames, nil
}

func processNamespaceCM(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	volumesCM, envCM, envFromCM, envFromInitContainerCM, err := retrieveUsedCM(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}
	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	configMapNames, unusedConfigmapNames, err := retrieveConfigMapNames(clientset, namespace, filterOpts)
	if err != nil {
		return nil, err
	}

	usedConfigMaps := make([]string, 0, len(volumesCM)+len(envCM)+len(envFromCM)+len(envFromInitContainerCM))
	usedConfigMaps = append(usedConfigMaps, volumesCM...)
	usedConfigMaps = append(usedConfigMaps, envCM...)
	usedConfigMaps = append(usedConfigMaps, envFromCM...)
	usedConfigMaps = append(usedConfigMaps, envFromInitContainerCM...)

	var diff []ResourceInfo

	for _, name := range CalculateResourceDifference(usedConfigMaps, configMapNames) {
		if exceptions.ConfigMaps.Match(name, namespace) {
			continue
		}
		diff = append(diff, ResourceInfo{Name: name, Reason: "ConfigMap is not used in any pod or container"})
	}

	diff = append(diff, unusedConfigmapNames...)

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(ctx, diff, clientset, namespace, "ConfigMap", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete ConfigMap %s in namespace %s: %v\n", diff, namespace, err)
		}
	}

	return diff, nil
}

func GetUnusedConfigmaps(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceCM(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["ConfigMap"] = diff
		case "resource":
			appendResources(resources, "ConfigMap", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
