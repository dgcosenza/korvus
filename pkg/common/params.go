package common

type Opts struct {
	DeleteFlag                  bool
	DryRun                      bool
	NoInteractive               bool
	Verbose                     bool
	Quiet                       bool
	ClusterName                 string
	WebhookURL                  string
	Channel                     string
	Token                       string
	SlackAllowCustomWebhookHost bool
	GroupBy                     string
	ShowReason                  bool
	Namespaced                  bool
	Concurrency                 int
	ExporterAddr                string
	ExporterMetricsPath         string
	ExporterInterval            string
	ScrapeTimeout               int64
}
