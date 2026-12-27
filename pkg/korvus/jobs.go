package korvus

import (
	_ "embed"
	"fmt"
	"os"
	"slices"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/jobs/jobs.json
var jobsConfig []byte

var jobFailureReasons = []string{"BackoffLimitExceeded", "DeadlineExceeded", "FailedIndexes"}

func processNamespaceJobs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	jobsList, err := clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var unusedJobNames []ResourceInfo

	for i := range jobsList.Items {
		job := &jobsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(job.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(job, filterOpts); pass {
			continue
		}

		if CheckFinalizers(job.Finalizers, job.DeletionTimestamp) {
			unusedJobNames = append(unusedJobNames, ResourceInfo{Name: job.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(job) {
			unusedJobNames = append(unusedJobNames, ResourceInfo{Name: job.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.Jobs.Match(job.Name, job.Namespace) {
			continue
		}

		// If the job has a completionTime and succeeded count greater than zero, the job has completed.
		if job.Status.CompletionTime != nil && job.Status.Succeeded > 0 {
			unusedJobNames = append(unusedJobNames, ResourceInfo{Name: job.Name, Reason: "Job has completed"})
			continue
		}

		for _, condition := range job.Status.Conditions {
			if condition.Status != corev1.ConditionTrue {
				continue
			}
			if condition.Type == batchv1.JobFailed && slices.Contains(jobFailureReasons, condition.Reason) {
				unusedJobNames = append(unusedJobNames, ResourceInfo{Name: job.Name, Reason: condition.Message})
				break
			}
			if condition.Type == batchv1.JobSuspended {
				unusedJobNames = append(unusedJobNames, ResourceInfo{Name: job.Name, Reason: condition.Message})
				break
			}
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedJobNames, err = DeleteResourceWithOptions(ctx, unusedJobNames, clientset, namespace, "Job", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Job %s in namespace %s: %v\n", unusedJobNames, namespace, err)
		}
	}

	return unusedJobNames, nil
}

func GetUnusedJobs(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceJobs(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Job"] = diff
		case "resource":
			appendResources(resources, "Job", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
