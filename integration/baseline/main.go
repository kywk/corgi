// baseline drives the standalone Gateway HTTP APIs from the isolated Compose network.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	databaseURL  = "host=postgres user=baseline password=baseline-only dbname=baseline sslmode=disable connect_timeout=5 application_name=baseline-observer statement_timeout=3000"
	probeEvery   = time.Second
	sampleEvery  = 100 * time.Millisecond
	workerPoll   = 50 * time.Millisecond
	submitWindow = 32 // Outstanding requests per Project, including ones waiting in the Gateway.
)

type profile struct {
	duration, workTime, drainTimeout time.Duration
	largeRate, smallRate, workers    int
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	mode := os.Getenv("EA4_MODE")
	var auxiliary func(context.Context) error
	switch mode {
	case "provider":
		auxiliary = serveProvider
	case "fault":
		auxiliary = simulateFault
	case "restore":
		auxiliary = verifyRestore
	}
	if auxiliary != nil {
		if err := auxiliary(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	var p profile
	flag.DurationVar(&p.duration, "duration", 30*time.Second, "period of incoming load")
	flag.DurationVar(&p.workTime, "work-time", 300*time.Millisecond, "simulated processing time per task")
	flag.DurationVar(&p.drainTimeout, "drain-timeout", time.Minute, "maximum wait for outstanding tasks")
	flag.IntVar(&p.largeRate, "large-rate", 40, "large Project submissions per second")
	flag.IntVar(&p.smallRate, "small-rate", 2, "small Project submissions per second")
	flag.IntVar(&p.workers, "workers", 8, "workers sharing both Projects")
	flag.Parse()
	if flag.NArg() != 0 || p.duration <= probeEvery || p.workTime < 0 || p.drainTimeout <= 0 ||
		p.smallRate < 1 || p.largeRate <= p.smallRate || p.largeRate > int(time.Second) ||
		p.workers < 1 || p.workers >= math.MaxInt32 {
		flag.Usage()
		os.Exit(2)
	}
	instances, _ := strconv.Atoi(os.Getenv("BASELINE_INSTANCES"))
	if instances != 1 && instances != 2 {
		log.Fatal("start the baseline with integration/baseline/run.sh")
	}
	rehearsal := mode == "upgrade"
	if rehearsal && (instances != 2 || p.workers < 2) {
		log.Fatal("EA4 uses two Gateways and at least two Workers for old and current node coexistence")
	}
	if err := run(ctx, p, instances, rehearsal); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, p profile, instances int, rehearsal bool) error {
	a := newAPI(instances)
	defer a.client.CloseIdleConnections()
	if err := a.waitReady(ctx); err != nil {
		return err
	}
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var version string
	var maxConnections int
	if err := db.QueryRowContext(ctx, `SELECT current_setting('server_version'), current_setting('max_connections')::int`).Scan(&version, &maxConnections); err != nil {
		return err
	}
	keys, nodes, err := a.seed(ctx, p.workers)
	if err != nil {
		return fmt.Errorf("seed Gateway fixture: %w", err)
	}
	var recovery recoverySeed
	if rehearsal {
		recovery, err = prepareRecovery(ctx, a)
		if err != nil {
			return fmt.Errorf("seed pre-upgrade model checkpoint: %w", err)
		}
	}
	probe := nodes[0]
	taskID, err := a.submit(ctx, "", keys[large], probeKey)
	if err != nil {
		return err
	}
	active, err := probe.claim(ctx, "", probeKey, taskID)
	if err != nil {
		return err
	}
	if active == nil || active.AttemptID == "" {
		return errors.New("renewal probe did not receive a lease")
	}

	started := time.Now()
	end := started.Add(p.duration)
	a.metrics = newHTTPMetrics(end)
	workCtx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()
	var workers, producers sync.WaitGroup
	currentWorkers := nodes[1:]
	var stopLegacy func() error
	var upgradeDone chan cutover
	if rehearsal {
		a.rolling = &rollingRoute{phase: "before", observed: &httpMetrics{phases: map[string]map[string]*httpStats{
			"before": {}, "survivor": {}, "mixed": {},
		}}}
		stopLegacy, err = a.startLegacy(workCtx, currentWorkers[0], p.workTime)
		if err != nil {
			return fmt.Errorf("start archived node runtime: %w", err)
		}
		currentWorkers = currentWorkers[1:]
		upgradeDone = make(chan cutover, 1)
		go func() { upgradeDone <- a.upgrade(ctx, started.Add(p.duration/4), end) }()
	}
	for _, n := range currentWorkers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			n.work(workCtx, p.workTime)
		}()
	}
	for project, rate := range map[string]int{large: p.largeRate, small: p.smallRate} {
		producers.Add(1)
		go func() {
			defer producers.Done()
			a.offer(ctx, project, keys[project], rate, started, end)
		}()
	}
	probeDone := make(chan renewalResult, 1)
	go func() { probeDone <- probe.measureRenewals(ctx, active, started, end) }()
	database := observe(ctx, db, end, a.hosts)
	producers.Wait()
	renewal := <-probeDone
	accounted, probeErr := probe.settle(ctx, db, active, taskID)
	drainErr := drain(ctx, db, p.drainTimeout)
	drainElapsed := time.Since(end)
	stopWorkers()
	workers.Wait()
	var legacyErr error
	if stopLegacy != nil {
		legacyErr = stopLegacy()
	}

	result := report{
		SchemaVersion: 1, Revision: os.Getenv("BASELINE_REVISION"), Dirty: os.Getenv("BASELINE_DIRTY") == "true",
		StartedAt: started.UTC(), Instances: instances, Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH,
		CPUs: runtime.NumCPU(), Postgres: version, PostgresMaxConnections: maxConnections,
		Workload: workloadReport{
			Duration: p.duration.String(), DrainTimeout: p.drainTimeout.String(), Workers: p.workers, WorkTime: p.workTime.String(),
			SmallRate: p.smallRate, LargeRate: p.largeRate, SubmitWindow: submitWindow,
			Heartbeat: probe.interval.String(), RenewalProbeInterval: probeEvery.String(), SampleInterval: sampleEvery.String(),
		},
		DrainMS: milliseconds(drainElapsed), Projects: make(map[string]projectResult),
		HTTP: a.metrics.finish(), Database: database, Renewal: renewal, ProbeSettlementVerified: accounted,
		Issues: []string{},
	}
	if drainErr != nil {
		result.Issues = append(result.Issues, "drain: "+drainErr.Error())
	}
	if probeErr != nil {
		result.Issues = append(result.Issues, "renewal probe: "+probeErr.Error())
	}
	if renewal.Extended != renewal.Target {
		result.Issues = append(result.Issues, "renewal probe did not verify all active lease extensions")
	}
	if database.Samples == 0 || database.Errors > 0 {
		result.Issues = append(result.Issues, "missing PostgreSQL samples")
	}
	if rehearsal {
		cutover := <-upgradeDone
		result.Upgrade = cutover.result
		cutover.result.HTTP = a.rolling.observed.finish()
		if legacyErr != nil {
			result.Issues = append(result.Issues, "legacy node: "+legacyErr.Error())
		}
		if cutover.err == nil {
			cutover.err = a.checkUpgrade(ctx, db, cutover.result, end)
		}
		if cutover.err == nil {
			candidate := newAPIHosts(a.hosts[1])
			defer candidate.client.CloseIdleConnections()
			var checkpoint string
			checkpoint, cutover.err = completeModelTask(ctx, candidate, recovery.token, beforeDump)
			if cutover.err == nil {
				cutover.err = a.verifyHistory(ctx, recovery.token, recovery.history, checkpoint)
			}
			cutover.result.DataCrossRead = cutover.err == nil
		}
		if cutover.err == nil {
			cutover.err = a.verifyMetrics(ctx, recovery.history, recovery.token, keys[large], keys[small], probe.token)
		}
		if cutover.err == nil {
			cutover.result.ExportBacklogEvents, cutover.err = a.verifyExportBacklog(ctx, db)
			cutover.result.MetricsVerified = cutover.err == nil
		}
		if cutover.err != nil {
			result.Issues = append(result.Issues, "rehearsal: "+cutover.err.Error())
		}
	}
	for _, project := range []string{large, small} {
		outcome, err := projectOutcome(ctx, db, project, started, end)
		if err != nil {
			result.Issues = append(result.Issues, fmt.Sprintf("%s outcomes: %v", project, err))
			continue
		}
		rate := p.largeRate
		if project == small {
			rate = p.smallRate
		}
		outcome.Target = offerCount(p.duration, rate)
		if stats := result.HTTP["pressure"]["submit_"+project]; stats != nil {
			outcome.Sent = stats.Requests
		}
		outcome.PeakOldestQueueMS = database.PeakOldestQueueMS[project]
		result.Projects[project] = outcome
		if outcome.Sent != outcome.Target || outcome.Accepted != outcome.Sent || outcome.Claimed != outcome.Accepted ||
			outcome.Completed != outcome.Claimed || outcome.Charges != outcome.Completed || outcome.ChargeMismatches != 0 {
			result.Issues = append(result.Issues, project+" workload or charge totals did not reconcile")
		}
	}
	if err := writeReport(result); err != nil {
		return err
	}
	if len(result.Issues) != 0 {
		return errors.New("baseline incomplete, see issues in the JSON report")
	}
	return nil
}

func writeReport(result any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func offerCount(duration time.Duration, rate int) int {
	fraction := duration % time.Second
	return int(duration/time.Second)*rate + int((fraction*time.Duration(rate)+time.Second-1)/time.Second)
}

func (a *api) offer(ctx context.Context, project, token string, rate int, started, end time.Time) {
	slots := make(chan struct{}, submitWindow)
	var requests sync.WaitGroup
	for sequence, count := 0, offerCount(end.Sub(started), rate); sequence < count; sequence++ {
		offset := time.Duration(sequence/rate)*time.Second + time.Duration(sequence%rate)*time.Second/time.Duration(rate)
		due := started.Add(offset)
		if !wait(ctx, time.Until(due)) || !time.Now().Before(end) {
			break
		}
		select {
		case slots <- struct{}{}:
			requests.Add(1)
			go func() {
				defer requests.Done()
				defer func() { <-slots }()
				_, _ = a.submit(ctx, "submit_"+project, token, "task-"+strconv.Itoa(sequence))
			}()
		default:
			// Record overload as the difference between target and sent.
		}
	}
	requests.Wait()
}

func (n node) work(ctx context.Context, duration time.Duration) {
	var active *assignment
	var completeAt time.Time
	nextBeat := time.Now().Add(n.interval)
	sequence := 0
	for ctx.Err() == nil {
		if !time.Now().Before(nextBeat) {
			_ = n.heartbeat(ctx, "heartbeat", active)
			nextBeat = time.Now().Add(n.interval)
		}
		if active == nil {
			claimed, err := n.claim(ctx, "claim", "claim-"+strconv.Itoa(sequence), "")
			if err != nil || claimed == nil || claimed.AttemptID == "" || claimed.Version < 1 {
				wait(ctx, workerPoll)
				continue
			}
			active, completeAt = claimed, time.Now().Add(duration)
			sequence++
		}
		if active.CancelRequested || !time.Now().Before(completeAt) {
			path, body := n.finishRequest(active)
			if err := n.api.request(ctx, "finish", http.MethodPost, path, n.token, body, nil, http.StatusOK); err == nil {
				active = nil
				continue
			}
			wait(ctx, workerPoll)
			continue
		}
		wait(ctx, min(time.Until(completeAt), time.Until(nextBeat)))
	}
}

func (n node) measureRenewals(ctx context.Context, active *assignment, started, end time.Time) renewalResult {
	result := renewalResult{Target: int((end.Sub(started) - 1) / probeEvery)}
	for due := started.Add(probeEvery); due.Before(end); due = due.Add(probeEvery) {
		if !wait(ctx, time.Until(due)) || !time.Now().Before(end) {
			break
		}
		if err := n.heartbeat(ctx, "renewal_probe", active); err != nil {
			result.Failed++
		} else {
			result.Extended++
		}
	}
	return result
}

func (n node) settle(ctx context.Context, db *sql.DB, active *assignment, taskID string) (bool, error) {
	path, body := n.finishRequest(active)
	for _, host := range n.api.hosts {
		if _, err := n.api.send(ctx, host, http.MethodPost, path, n.token, body, nil, http.StatusOK); err != nil {
			return false, err
		}
	}
	var correct bool
	err := db.QueryRowContext(ctx, `SELECT count(*)=1 AND count(*) FILTER (
		WHERE t.status='succeeded' AND c.amount_minor=1 AND c.currency='TWD')=1
		FROM gateway_tasks t JOIN gateway_task_charges c ON c.task_id=t.id WHERE t.id=$1`, taskID).Scan(&correct)
	if err == nil && !correct {
		err = errors.New("probe did not settle at the fixture price")
	}
	return correct, err
}

func drain(ctx context.Context, db *sql.DB, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		var pending bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM gateway_tasks
			WHERE status IN ('queued','running','cancelling') AND idempotency_key<>$1)`, probeKey).Scan(&pending)
		if err != nil || !pending {
			return err
		}
		if !wait(ctx, sampleEvery) {
			return ctx.Err()
		}
	}
}
