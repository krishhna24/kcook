package bench

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/llm"
)

type Cell struct {
	Agent   string `json:"agent"`
	TaskID  string `json:"task_id"`
	Attempt int    `json:"attempt"`
}

func (c Cell) String() string { return fmt.Sprintf("%s/%s#%d", c.Agent, c.TaskID, c.Attempt+1) }

type Exec struct {
	Round    int       `json:"round"`
	Slot     int       `json:"slot"`
	Try      int       `json:"try"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Final    bool      `json:"final"`
}

type ScheduleOptions struct {
	Attempts            int
	Shuffle             bool
	Seed                uint64
	Ledger              []Record
	Sink                func(Record) error
	MaxRequeues         int
	MaxConsecutiveInfra int
	Progress            io.Writer
}

const (
	DefaultMaxRequeues         = 3
	DefaultMaxConsecutiveInfra = 6
)

const (
	StatusComplete      = "complete"
	StatusIncomplete    = "incomplete"
	StatusStoppedQuota  = "stopped: quota"
	StatusStoppedBudget = "stopped: budget"
	StatusStoppedInfra  = "stopped: infra"
	StatusInterrupted   = "interrupted"
)

type ScheduleOutcome struct {
	Records    []Record   `json:"-"`
	Executions []Record   `json:"-"`
	Status     string     `json:"status"`
	Detail     string     `json:"detail,omitempty"`
	Missing    []Cell     `json:"missing,omitempty"`
	Order      [][]string `json:"order"`
}

func RoundOrder(ids []string, seed uint64, round int, noShuffle bool) []string {
	out := append([]string(nil), ids...)
	if noShuffle {
		return out
	}
	r := rand.New(rand.NewPCG(seed, 0x6b636f6f6b^uint64(round)))
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

type Dependent interface {
	DependsOn() string
}

type peersKey struct{}

type peers struct {
	mu   sync.Mutex
	recs map[Cell]Record
}

func PeerRecord(ctx context.Context, agent string, taskID string) (Record, bool) {
	p, _ := ctx.Value(peersKey{}).(*peers)
	if p == nil {
		return Record{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.recs[Cell{Agent: agent, TaskID: taskID, Attempt: llm.AttemptFrom(ctx)}]
	return r, ok
}

func (r *Runner) RunSchedule(ctx context.Context, agents []Agent, tasks []Task, o ScheduleOptions) (*ScheduleOutcome, error) {
	if r.Validator == nil {
		return nil, errors.New("bench: runner has no validator")
	}
	if o.Attempts < 1 {
		return nil, fmt.Errorf("bench: %d attempts", o.Attempts)
	}
	maxRequeue := o.MaxRequeues
	if maxRequeue <= 0 {
		maxRequeue = DefaultMaxRequeues
	}
	maxConsec := o.MaxConsecutiveInfra
	if maxConsec <= 0 {
		maxConsec = DefaultMaxConsecutiveInfra
	}
	progress := o.Progress
	if progress == nil {
		progress = io.Discard
	}
	logf := func(format string, args ...any) { _, _ = fmt.Fprintf(progress, format, args...) }
	byID := map[string]Task{}
	var ids []string
	for _, t := range tasks {
		if _, dup := byID[t.ID]; dup {
			return nil, fmt.Errorf("bench: task %s listed twice", t.ID)
		}
		byID[t.ID] = t
		ids = append(ids, t.ID)
	}
	agentPos := map[string]int{}
	for i, a := range agents {
		if _, dup := agentPos[a.Name()]; dup {
			return nil, fmt.Errorf("bench: agent %s listed twice", a.Name())
		}
		agentPos[a.Name()] = i
	}
	for i, a := range agents {
		if d, ok := a.(Dependent); ok {
			p, ok := agentPos[d.DependsOn()]
			if !ok || p >= i {
				return nil, fmt.Errorf("bench: agent %s needs agent %s earlier in the agent list", a.Name(), d.DependsOn())
			}
		}
	}

	out := &ScheduleOutcome{}
	var plan []Cell
	slotOf := map[Cell]int{}
	for j := range o.Attempts {
		order := RoundOrder(ids, o.Seed, j, !o.Shuffle)
		out.Order = append(out.Order, order)
		for _, id := range order {
			for _, a := range agents {
				c := Cell{Agent: a.Name(), TaskID: id, Attempt: j}
				slotOf[c] = len(plan)
				plan = append(plan, c)
			}
		}
	}

	pr := &peers{recs: map[Cell]Record{}}
	tries := map[Cell]int{}
	for _, rec := range o.Ledger {
		c := Cell{Agent: rec.Agent, TaskID: rec.TaskID, Attempt: rec.AttemptIndex}
		out.Executions = append(out.Executions, rec)
		tries[c]++
		if rec.Class.Final() {
			pr.recs[c] = rec
		}
	}
	ctx = context.WithValue(ctx, peersKey{}, pr)
	agentByName := map[string]Agent{}
	for _, a := range agents {
		agentByName[a.Name()] = a
	}

	consec := 0
	requeued := map[Cell]int{}
	stop := func(status, detail string) {
		out.Status, out.Detail = status, detail
	}
	runCell := func(c Cell) (Record, error) {
		tries[c]++
		rec := r.execute(ctx, agentByName[c.Agent], byID[c.TaskID], c.Attempt)
		rec.Exec.Round, rec.Exec.Slot, rec.Exec.Try = c.Attempt, slotOf[c], tries[c]
		rec.Exec.Final = rec.Class.Final()
		out.Executions = append(out.Executions, rec)
		if o.Sink != nil {
			if err := o.Sink(rec); err != nil {
				return rec, fmt.Errorf("bench: persist %s: %w", c, err)
			}
		}
		status := string(rec.Class)
		if rec.LLM != nil && rec.LLM.InfraKind != "" && rec.Class == ClassInfra {
			status += " (" + string(rec.LLM.InfraKind) + ")"
		} else if rec.Verdict.FailureKind != "" && !rec.Verdict.Passed {
			status += ": " + rec.Verdict.FailureKind
		}
		logf("  round %d  %-28s %-14s %s\n", c.Attempt+1, c.TaskID, c.Agent, status)
		if rec.Exec.Final {
			pr.mu.Lock()
			pr.recs[c] = rec
			pr.mu.Unlock()
		}
		return rec, nil
	}

	var queue []Cell
	done := func(c Cell) bool { _, ok := pr.recs[c]; return ok }
	visit := func(c Cell) (bool, error) {
		if err := ctx.Err(); err != nil {
			stop(StatusInterrupted, err.Error())
			return false, nil
		}
		if d, ok := agentByName[c.Agent].(Dependent); ok && !done(Cell{Agent: d.DependsOn(), TaskID: c.TaskID, Attempt: c.Attempt}) {
			queue = append(queue, c)
			return true, nil
		}
		rec, err := runCell(c)
		if err != nil {
			return false, err
		}
		if rec.Class != ClassInfra {
			consec = 0
			return true, nil
		}
		if ctx.Err() != nil {
			stop(StatusInterrupted, ctx.Err().Error())
			return false, nil
		}
		kind := rec.LLM.InfraKind
		switch kind {
		case InfraQuota:
			stop(StatusStoppedQuota, rec.LLM.InfraErr)
			return false, nil
		case InfraBudget:
			stop(StatusStoppedBudget, rec.LLM.InfraErr)
			return false, nil
		case InfraFatal:
			stop(StatusStoppedInfra, "fatal provider error (auth, payment or model gone): "+rec.LLM.InfraErr)
			return false, nil
		}
		consec++
		if consec >= maxConsec {
			stop(StatusStoppedInfra, fmt.Sprintf("%d infra failures in a row; last: %s", consec, rec.LLM.InfraErr))
			return false, nil
		}
		if requeued[c] < maxRequeue {
			requeued[c]++
			queue = append(queue, c)
		}
		return true, nil
	}
	drain := func() (bool, error) {
		for len(queue) > 0 {
			q := queue
			queue = nil
			progressed := false
			for _, c := range q {
				if done(c) {
					continue
				}
				before := len(out.Executions)
				ok, err := visit(c)
				if err != nil || !ok {
					return ok, err
				}
				progressed = progressed || len(out.Executions) > before
			}
			if !progressed {
				queue = nil
			}
		}
		return true, nil
	}

	round := -1
	for _, c := range plan {
		if c.Attempt != round {
			if ok, err := drain(); err != nil || !ok {
				return finishOutcome(out, plan, slotOf, pr), err
			}
			round = c.Attempt
			logf("round %d/%d\n", round+1, o.Attempts)
		}
		if done(c) {
			continue
		}
		if ok, err := visit(c); err != nil || !ok {
			return finishOutcome(out, plan, slotOf, pr), err
		}
	}
	if ok, err := drain(); err != nil || !ok {
		return finishOutcome(out, plan, slotOf, pr), err
	}
	res := finishOutcome(out, plan, slotOf, pr)
	if out.Status == "" {
		if len(res.Missing) == 0 {
			out.Status = StatusComplete
		} else {
			out.Status = StatusIncomplete
			out.Detail = fmt.Sprintf("%d cell(s) still failing for infrastructure reasons after %d re-queues; --resume retries them", len(res.Missing), maxRequeue)
		}
	}
	return res, nil
}

func finishOutcome(out *ScheduleOutcome, cells []Cell, slotOf map[Cell]int, pr *peers) *ScheduleOutcome {
	out.Records = out.Records[:0]
	for _, c := range cells {
		if rec, ok := pr.recs[c]; ok {
			rec.Exec.Slot = slotOf[c]
			out.Records = append(out.Records, rec)
		} else {
			out.Missing = append(out.Missing, c)
		}
	}
	return out
}

func (r *Runner) execute(ctx context.Context, ag Agent, t Task, j int) Record {
	now := r.Now
	if now == nil {
		now = time.Now
	}
	timeout := r.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	rec := Record{
		Agent: ag.Name(), TaskID: t.ID, Kind: t.Kind, Difficulty: t.Difficulty, Category: t.Category, AttemptIndex: j,
		Exec: &Exec{Started: now().UTC()},
	}
	actx := llm.WithAttempt(ctx, j)
	actx, clock, cancel := withPausableTimeout(actx, timeout)
	tl := &tally{clock: clock}
	actx = withTally(actx, tl)
	start := now()
	a, err := safeRun(actx, ag, t)
	elapsed := now().Sub(start)
	timedOut := errors.Is(context.Cause(actx), errAgentWallTime)
	cancel()
	st := tl.snapshot()
	rec.LLM = &st
	if a.WallTime == 0 {
		a.WallTime = elapsed
	}
	if err != nil && a.Err == "" {
		a.Err = err.Error()
	}
	if timedOut && a.Err == "" {
		a.Err = errAgentWallTime.Error()
	}
	rec.Attempt = a
	defer func() { rec.Exec.Finished = now().UTC() }()

	if st.InfraErrors > 0 {
		rec.Class = ClassInfra
		rec.Exec.Finished = now().UTC()
		return rec
	}
	if ctx.Err() != nil {
		rec.Class = ClassInfra
		st.InfraKind, st.InfraErr = "", "interrupted: "+ctx.Err().Error()
		rec.LLM = &st
		rec.Exec.Finished = now().UTC()
		return rec
	}
	v, verr := r.Validator.Validate(ctx, t, a)
	switch {
	case verr != nil:
		rec.InfraErr = verr.Error()
		v = Verdict{FailureKind: "infra", Detail: verr.Error()}
	case v.Passed && !v.Compiled:
		rec.InfraErr = "validator reported passed without compiled"
		v.Passed = false
	}
	rec.Verdict = v
	switch {
	case rec.InfraErr != "":
		rec.Class = ClassInvalid
	case v.Passed:
		rec.Class = ClassPass
	case timedOut:
		rec.Class = ClassModelTimeout
	case err != nil && (strings.HasPrefix(err.Error(), "agent panic:") || !isLLMError(err)):
		rec.Class = ClassInvalid
	case isBudgetStop(a.Err):
		rec.Class = ClassModelTimeout
	default:
		rec.Class = ClassModelFailure
	}
	return rec
}

func isLLMError(err error) bool {
	return strings.HasPrefix(err.Error(), "llm: ") || errors.Is(err, llm.ErrFakeExhausted) || errors.Is(err, llm.ErrCassetteMiss)
}

func isBudgetStop(s string) bool {
	return strings.HasPrefix(s, "budget: wall time") || strings.HasPrefix(s, "budget: tool calls") || strings.Contains(s, "max_tokens")
}

const LedgerFile = "records.jsonl"

func AppendLedger(path string, rec Record) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func ReadLedger(path string) ([]Record, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var bad error
	line := 0
	for sc.Scan() {
		line++
		if bad != nil {
			return nil, bad
		}
		b := sc.Bytes()
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var rec Record
		if err := json.Unmarshal(b, &rec); err != nil {
			bad = fmt.Errorf("%s:%d: %w", path, line, err)
			continue
		}
		if rec.Exec == nil {
			return nil, fmt.Errorf("%s:%d: record without exec", path, line)
		}
		out = append(out, rec)
	}
	return out, sc.Err()
}

func SentOn(ledger []Record, day string) int {
	n := 0
	for _, r := range ledger {
		if r.LLM != nil && r.Exec != nil && r.Exec.Finished.UTC().Format("2006-01-02") == day {
			n += r.LLM.Requests
		}
	}
	return n
}
