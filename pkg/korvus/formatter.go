package korvus

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/olekukonko/tablewriter"
	"github.com/olekukonko/tablewriter/tw"
	"sigs.k8s.io/yaml"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/utils"
)

type ResourceInfo struct {
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

func newTableWriter(w io.Writer) *tablewriter.Table {
	return tablewriter.NewTable(
		w,
		tablewriter.WithSymbols(tw.NewSymbols(tw.StyleASCII)),
		tablewriter.WithColumnMax(60),
	)
}

func setTableHeader(table *tablewriter.Table, header []string) {
	headerArgs := make([]any, len(header))
	for i, column := range header {
		headerArgs[i] = column
	}
	table.Header(headerArgs...)
}

var ansiEscapeSequenceRe = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\))")

// sanitizeTableCell strips ANSI terminal escape sequences and replaces control
// characters so untrusted Kubernetes messages/annotations cannot inject terminal
// control sequences into CLI table output.
func sanitizeTableCell(s string) string {
	cleaned := ansiEscapeSequenceRe.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		switch {
		case r == '\x1b':
			continue
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func getTableRow(index int, columns ...string) []string {
	row := make([]string, 0, len(columns)+1)
	row = append(row, fmt.Sprintf("%d", index+1))
	for _, col := range columns {
		row = append(row, sanitizeTableCell(col))
	}
	return row
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sortedResourceInfos(items []ResourceInfo) []ResourceInfo {
	if len(items) <= 1 {
		return items
	}
	out := slices.Clone(items)
	slices.SortFunc(out, func(a, b ResourceInfo) int {
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.Reason, b.Reason)
	})
	return out
}

func formatUnusedResources(ctx context.Context, resources map[string]map[string][]ResourceInfo, outputFormat string, opts common.Opts) (string, error) {
	switch outputFormat {
	case "table":
		outputBuffer := FormatOutput(resources, opts)
		return sendSlackIfConfigured(ctx, outputBuffer.String(), opts)
	case "json", "yaml":
		var (
			marshaled []byte
			err       error
		)
		if !opts.ShowReason {
			compact := make(map[string]map[string][]string)
			for _, outerKey := range sortedMapKeys(resources) {
				innerMap := resources[outerKey]
				for _, innerKey := range sortedMapKeys(innerMap) {
					infoSlice := sortedResourceInfos(innerMap[innerKey])
					if len(infoSlice) == 0 {
						continue
					}
					if _, ok := compact[outerKey]; !ok {
						compact[outerKey] = make(map[string][]string)
					}
					names := make([]string, 0, len(infoSlice))
					for _, info := range infoSlice {
						names = append(names, info.Name)
					}
					compact[outerKey][innerKey] = names
				}
			}
			marshaled, err = json.MarshalIndent(compact, "", "  ")
		} else {
			detailed := make(map[string]map[string][]ResourceInfo)
			for _, outerKey := range sortedMapKeys(resources) {
				innerMap := resources[outerKey]
				for _, innerKey := range sortedMapKeys(innerMap) {
					infoSlice := sortedResourceInfos(innerMap[innerKey])
					if len(infoSlice) == 0 {
						continue
					}
					if _, ok := detailed[outerKey]; !ok {
						detailed[outerKey] = make(map[string][]ResourceInfo)
					}
					detailed[outerKey][innerKey] = infoSlice
				}
			}
			marshaled, err = json.MarshalIndent(detailed, "", "  ")
		}
		if err != nil {
			return "", err
		}
		if outputFormat == "yaml" {
			marshaled, err = yaml.JSONToYAML(marshaled)
			if err != nil {
				return "", err
			}
		}
		return string(marshaled), nil
	default:
		return "", fmt.Errorf("unsupported output format: %s", outputFormat)
	}
}

func sendSlackIfConfigured(ctx context.Context, tableOutput string, opts common.Opts) (string, error) {
	if opts.WebhookURL == "" && (opts.Channel == "" || opts.Token == "") {
		return tableOutput, nil
	}
	slackOutput := tableOutput
	if opts.ClusterName != "" {
		slackOutput = fmt.Sprintf("Cluster: %s\n\n%s", opts.ClusterName, slackOutput)
	}
	if err := utils.SendToSlackContext(ctx, utils.SlackMessage{}, opts, slackOutput); err != nil {
		return "", fmt.Errorf("failed to send message to slack: %w", err)
	}
	return tableOutput, nil
}

func unusedResourceFormatter(outputFormat string, outputBuffer bytes.Buffer, opts common.Opts, jsonResponse []byte) (string, error) {
	switch outputFormat {
	case "table":
		return sendSlackIfConfigured(context.Background(), outputBuffer.String(), opts)
	case "json", "yaml":
		var resources map[string]map[string][]ResourceInfo
		if err := json.Unmarshal(jsonResponse, &resources); err != nil {
			return "", err
		}
		return formatUnusedResources(context.Background(), resources, outputFormat, opts)
	default:
		return "", fmt.Errorf("unsupported output format: %s", outputFormat)
	}
}

func FormatOutput(resources map[string]map[string][]ResourceInfo, opts common.Opts) bytes.Buffer {
	var output bytes.Buffer
	switch opts.GroupBy {
	case "namespace", "":
		for _, namespace := range sortedMapKeys(resources) {
			output.WriteString(formatOutputForNamespace(namespace, resources[namespace], opts))
		}
	case "resource":
		for _, resource := range sortedMapKeys(resources) {
			output.WriteString(formatOutputForResource(resource, resources[resource], opts))
		}
	}
	return output
}

func formatOutputForNamespace(namespace string, resources map[string][]ResourceInfo, opts common.Opts) string {
	var buf strings.Builder
	table := newTableWriter(&buf)
	groupBy := opts.GroupBy
	if groupBy == "" {
		groupBy = "namespace"
	}
	setTableHeader(table, getTableHeader(groupBy, opts.ShowReason))
	allEmpty := true
	var index int
	for _, resourceType := range sortedMapKeys(resources) {
		for _, info := range sortedResourceInfos(resources[resourceType]) {
			row := getTableRow(index, resourceType, info.Name)
			if opts.ShowReason {
				row = append(row, sanitizeTableCell(info.Reason))
			}
			_ = table.Append(row)
			allEmpty = false
			index++
		}
	}
	if allEmpty {
		if opts.Verbose {
			return fmt.Sprintf("No unused resources found in the namespace: %q\n", namespace)
		}
		return ""
	}

	_ = table.Render()
	return fmt.Sprintf("Unused resources in namespace: %q\n%s\n", namespace, buf.String())
}

func formatOutputForResource(resource string, resources map[string][]ResourceInfo, opts common.Opts) string {
	plural := resourcePluralName(resource)
	if len(resources) == 0 {
		if opts.Verbose {
			return fmt.Sprintf("No unused %s found\n", plural)
		}
		return ""
	}
	var buf bytes.Buffer
	table := newTableWriter(&buf)
	setTableHeader(table, getTableHeader(opts.GroupBy, opts.ShowReason))
	allEmpty := true
	var index int
	for _, ns := range sortedMapKeys(resources) {
		for _, info := range sortedResourceInfos(resources[ns]) {
			row := getTableRow(index, ns, info.Name)
			if opts.ShowReason {
				row = append(row, sanitizeTableCell(info.Reason))
			}
			_ = table.Append(row)
			allEmpty = false
			index++
		}
	}
	if allEmpty {
		if opts.Verbose {
			return fmt.Sprintf("No unused %s found\n", plural)
		}
		return ""
	}
	_ = table.Render()
	return fmt.Sprintf("Unused %s:\n%s\n", plural, buf.String())
}

func appendResources(resources map[string]map[string][]ResourceInfo, resourceType, namespace string, diff []ResourceInfo) {
	for _, d := range diff {
		if _, ok := resources[resourceType]; !ok {
			resources[resourceType] = make(map[string][]ResourceInfo)
		}
		resources[resourceType][namespace] = append(resources[resourceType][namespace], d)
	}
}

func getTableHeader(groupBy string, showReason bool) []string {
	switch groupBy {
	case "namespace":
		if showReason {
			return []string{
				"#",
				"RESOURCE TYPE",
				"RESOURCE NAME",
				"REASON",
			}
		}
		return []string{
			"#",
			"RESOURCE TYPE",
			"RESOURCE NAME",
		}
	case "resource":
		if showReason {
			return []string{
				"#",
				"NAMESPACE",
				"RESOURCE NAME",
				"REASON",
			}
		}
		return []string{
			"#",
			"NAMESPACE",
			"RESOURCE NAME",
		}
	default:
		return nil
	}
}

func getTableRowResourceInfo(index int, resourceType string, resource ResourceInfo, showReason bool) []string {
	row := []string{
		fmt.Sprintf("%d", index+1),
		sanitizeTableCell(resourceType),
		sanitizeTableCell(resource.Name),
	}
	if showReason {
		row = append(row, sanitizeTableCell(resource.Reason))
	}
	return row
}

func FormatOutputAll(namespace string, allDiffs []ResourceDiff, opts common.Opts) string {
	var buf strings.Builder
	table := newTableWriter(&buf)
	groupBy := opts.GroupBy
	if groupBy == "" {
		groupBy = "namespace"
	}
	setTableHeader(table, getTableHeader(groupBy, opts.ShowReason))
	allEmpty := true
	var index int
	for _, data := range allDiffs {
		for _, info := range sortedResourceInfos(data.diff) {
			row := getTableRowResourceInfo(index, data.resourceType, info, opts.ShowReason)
			_ = table.Append(row)
			allEmpty = false
			index++
		}
	}
	if allEmpty {
		if opts.Verbose {
			return fmt.Sprintf("No unused resources found in the namespace: %q\n", namespace)
		}
		return ""
	}

	_ = table.Render()
	return fmt.Sprintf("Unused resources in namespace: %q\n%s\n", namespace, buf.String())
}
