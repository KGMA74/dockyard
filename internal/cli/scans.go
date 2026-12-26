package cli

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"dockyard/internal/reference"
)

// Scans cover images and libraries alike: a library is stored in its own
// repository under pkg/, and scanned by version.

// Scan is one row of /api/admin/scans.
type Scan struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Reference     string `json:"reference"`
	Digest        string `json:"digest"`
	Status        string `json:"status"`
	RequestedBy   string `json:"requested_by"`
	TrivyVersion  string `json:"trivy_version"`
	CriticalCount int    `json:"critical_count"`
	HighCount     int    `json:"high_count"`
	MediumCount   int    `json:"medium_count"`
	LowCount      int    `json:"low_count"`
	UnknownCount  int    `json:"unknown_count"`
	Error         string `json:"error"`
	CreatedAt     string `json:"created_at"`
}

// Done reports whether the scan will not change any more.
func (s Scan) Done() bool { return s.Status == "succeeded" || s.Status == "failed" }

// Findings is the one-line summary of the counts.
func (s Scan) Findings() string {
	if s.Status != "succeeded" {
		return "-"
	}
	return fmt.Sprintf("%d critical, %d high, %d medium, %d low", s.CriticalCount, s.HighCount, s.MediumCount, s.LowCount)
}

// resolveRepo turns what a person types into the repository the server
// knows. An image is its own name; a library can be named as its build tool
// names it:
//
//	com.example:auth   or maven:com.example:auth   → pkg/maven/com/example/auth
//	@team/auth         or npm:auth                 → pkg/npm/scoped/team/auth, pkg/npm/plain/auth
//	pypi:my-lib, cargo:my-lib                      → pkg/pypi/my-lib, pkg/cargo/my-lib
func resolveRepo(name string) (string, error) {
	format, rest, prefixed := strings.Cut(name, ":")
	if !prefixed {
		if strings.HasPrefix(name, "@") {
			return reference.NpmRepo(name)
		}
		return name, nil // an image, or already pkg/…
	}
	switch format {
	case "npm":
		return reference.NpmRepo(rest)
	case "pypi":
		return reference.PypiRepo(rest)
	case "cargo":
		return reference.CargoRepo(rest)
	case "composer":
		return reference.ComposerRepo(rest)
	case "go":
		return reference.GoRepo(rest)
	case "maven":
		return mavenRepo(rest)
	}
	// No ecosystem named: group:artifact, as Gradle writes it. Image names
	// never hold a colon.
	return mavenRepo(name)
}

func mavenRepo(coords string) (string, error) {
	group, artifact, ok := strings.Cut(coords, ":")
	if !ok || group == "" || artifact == "" || strings.Contains(artifact, ":") {
		return "", fmt.Errorf("%q: a Maven library is named group:artifact", coords)
	}
	return "pkg/maven/" + strings.ReplaceAll(group, ".", "/") + "/" + artifact, nil
}

func scansCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scans",
		Short: "Vulnerability scans of images and libraries (admin)",
		Long: `Run and read Trivy scans. An image is named as you push it; a library
as its build tool names it: com.example:auth, @team/auth, pypi:my-lib, cargo:my-lib,
composer:my-team/my-lib, go:example.com/my-lib.`,
	}
	cmd.AddCommand(scansListCmd(), scansShowCmd(), scansRunCmd(), scansReportCmd())
	return cmd
}

func scansListCmd() *cobra.Command {
	var limit int
	var digest string
	cmd := &cobra.Command{
		Use:   "list [image-or-library]",
		Short: "List scans, newest first",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client()
			if err != nil {
				return err
			}
			query := url.Values{"limit": {strconv.Itoa(limit)}}
			if len(args) == 1 {
				repo, err := resolveRepo(args[0])
				if err != nil {
					return err
				}
				query.Set("name", repo)
			}
			if digest != "" {
				query.Set("digest", digest)
			}
			var out struct {
				Scans []Scan `json:"scans"`
				Count int    `json:"count"`
			}
			if err := c.GetJSON("/api/admin/scans?"+query.Encode(), &out); err != nil {
				return err
			}
			w := table("ID", "REPOSITORY", "REFERENCE", "STATUS", "FINDINGS", "CREATED")
			for _, s := range out.Scans {
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", s.ID, s.Name, s.Reference, s.Status, s.Findings(), s.CreatedAt)
			}
			return w.Flush()
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "how many scans to show")
	cmd.Flags().StringVar(&digest, "digest", "", "only the scans of this digest")
	return cmd
}

func scansShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <scan-id>",
		Short: "Show one scan",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client()
			if err != nil {
				return err
			}
			s, err := getScan(c, args[0])
			if err != nil {
				return err
			}
			printScan(cmd.OutOrStdout(), s)
			return nil
		},
	}
}

func scansRunCmd() *cobra.Command {
	var wait bool
	var timeout, interval time.Duration
	var failOn string
	cmd := &cobra.Command{
		Use:   "run <image-or-library> <tag-or-version>",
		Short: "Scan an image tag or a library version",
		Long: `Scan an image tag or a library version. With --wait, the command returns
once the scan is over; --fail-on makes it fail when findings reach a severity,
to stop a pipeline.

  dockyard-cli scans run team/app 1.4.0 --wait
  dockyard-cli scans run com.example:auth 1.0.0 --wait --fail-on high`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if wait {
				if _, err := severityRank(failOn); err != nil {
					return err
				}
			} else if failOn != "" {
				return errors.New("--fail-on needs --wait")
			}
			c, err := client()
			if err != nil {
				return err
			}
			repo, err := resolveRepo(args[0])
			if err != nil {
				return err
			}
			var out struct {
				Scan   Scan `json:"scan"`
				Cached bool `json:"cached"`
			}
			payload := map[string]string{"name": repo, "reference": args[1]}
			if err := c.JSON(http.MethodPost, "/api/admin/scans", payload, &out); err != nil {
				return err
			}
			stdout := cmd.OutOrStdout()
			if out.Cached {
				_, _ = fmt.Fprintf(stdout, "Scan %d reused: this digest was scanned recently\n", out.Scan.ID)
			} else {
				_, _ = fmt.Fprintf(stdout, "Scan %d queued for %s:%s\n", out.Scan.ID, repo, args[1])
			}
			if !wait {
				return nil
			}
			s, err := waitForScan(c, out.Scan, timeout, interval)
			if err != nil {
				return err
			}
			printScan(stdout, s)
			return checkFailOn(s, failOn)
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for the scan to finish")
	cmd.Flags().DurationVar(&timeout, "timeout", 15*time.Minute, "how long --wait waits")
	cmd.Flags().DurationVar(&interval, "interval", 2*time.Second, "how often --wait asks")
	cmd.Flags().StringVar(&failOn, "fail-on", "", "with --wait: fail on findings of this severity or worse (critical, high, medium, low)")
	return cmd
}

func scansReportCmd() *cobra.Command {
	var format, lang, output string
	cmd := &cobra.Command{
		Use:   "report <scan-id>",
		Short: "Download a scan's report: json, csv or pdf",
		Long: `Download a scan's report. The file is named as the console names it,
unless -o says otherwise; -o - writes to stdout.

  dockyard-cli scans report 42 --format pdf --lang fr
  dockyard-cli scans report 42 -o - | jq '.Results[].Vulnerabilities[]?.VulnerabilityID'`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch format {
			case "json", "csv", "pdf":
			default:
				return fmt.Errorf("--format must be json, csv or pdf, not %q", format)
			}
			if _, err := strconv.ParseInt(args[0], 10, 64); err != nil {
				return fmt.Errorf("%q is not a scan id", args[0])
			}
			c, err := client()
			if err != nil {
				return err
			}
			query := url.Values{"format": {format}}
			if lang != "" {
				query.Set("lang", lang)
			}
			resp, err := c.Do(http.MethodGet, "/api/admin/scans/"+args[0]+"/report?"+query.Encode(), nil, "")
			if err != nil {
				return err
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				return apiError(resp)
			}
			if output == "-" {
				_, err := io.Copy(cmd.OutOrStdout(), resp.Body)
				return err
			}
			if output == "" {
				output = reportName(resp.Header.Get("Content-Disposition"), args[0], format)
			}
			n, err := writeFile(output, resp.Body)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Report of scan %s → %s (%d bytes)\n", args[0], output, n)
			return nil
		},
	}
	cmd.Flags().StringVarP(&format, "format", "f", "json", "json, csv or pdf")
	cmd.Flags().StringVar(&lang, "lang", "", "language of the PDF: en or fr")
	cmd.Flags().StringVarP(&output, "output", "o", "", "file to write, - for stdout (default: the server's name)")
	return cmd
}

func getScan(c *Client, id string) (Scan, error) {
	var s Scan
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return s, fmt.Errorf("%q is not a scan id", id)
	}
	err := c.GetJSON("/api/admin/scans/"+id, &s)
	return s, err
}

func waitForScan(c *Client, s Scan, timeout, interval time.Duration) (Scan, error) {
	deadline := time.Now().Add(timeout)
	for !s.Done() {
		if time.Now().After(deadline) {
			return s, fmt.Errorf("scan %d still %s after %s", s.ID, s.Status, timeout)
		}
		time.Sleep(interval)
		var err error
		if s, err = getScan(c, strconv.FormatInt(s.ID, 10)); err != nil {
			return s, err
		}
	}
	if s.Status == "failed" {
		return s, fmt.Errorf("scan %d failed: %s", s.ID, s.Error)
	}
	return s, nil
}

func printScan(w io.Writer, s Scan) {
	_, _ = fmt.Fprintf(w, "Scan %d  %s:%s\n", s.ID, s.Name, s.Reference)
	_, _ = fmt.Fprintf(w, "  status    %s\n", s.Status)
	if s.Digest != "" {
		_, _ = fmt.Fprintf(w, "  digest    %s\n", s.Digest)
	}
	_, _ = fmt.Fprintf(w, "  findings  %s\n", s.Findings())
	if s.Error != "" {
		_, _ = fmt.Fprintf(w, "  error     %s\n", s.Error)
	}
	if s.TrivyVersion != "" {
		_, _ = fmt.Fprintf(w, "  trivy     %s\n", s.TrivyVersion)
	}
}

var severities = []string{"low", "medium", "high", "critical"}

// severityRank: "" (no threshold) is 0, then low is 1 … critical 4.
func severityRank(severity string) (int, error) {
	if severity == "" {
		return 0, nil
	}
	for i, s := range severities {
		if strings.EqualFold(severity, s) {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("--fail-on must be one of %s", strings.Join(severities, ", "))
}

func checkFailOn(s Scan, failOn string) error {
	rank, err := severityRank(failOn)
	if err != nil || rank == 0 {
		return err
	}
	counts := []int{s.LowCount, s.MediumCount, s.HighCount, s.CriticalCount}
	found := 0
	for _, n := range counts[rank-1:] {
		found += n
	}
	if found > 0 {
		return fmt.Errorf("%d finding(s) of severity %s or worse in %s:%s", found, strings.ToLower(failOn), s.Name, s.Reference)
	}
	return nil
}

// reportName takes the server's file name, without any directory in it.
func reportName(disposition, id, format string) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil {
		if name := filepath.Base(params["filename"]); name != "." && name != "/" && name != "" && name != ".." {
			return name
		}
	}
	return "dockyard-scan-" + id + "." + format
}

func writeFile(name string, r io.Reader) (int64, error) {
	f, err := os.Create(name)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return n, err
}
