package mps

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// ---------------------------------------------------------------- API

func registerWorkflowActions(srv *openapi.Server, svc *Service) {
	reg := func(name string, doc string, h openapi.Handler) {
		srv.RegisterVersioned(name, APIVersion, openapi.AuthUser, doc, h)
	}

	reg("AddMediaWorkflow", "Creates a media workflow (DAG of activities).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Name     string   `json:"Name" validate:"required"`
			Topology Topology `json:"Topology" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		w, err := svc.CreateWorkflow(ctx, tenantID, in.Name, in.Topology)
		if err != nil {
			return nil, err
		}
		return map[string]any{"MediaWorkflow": workflowDTO(w)}, nil
	})

	reg("UpdateMediaWorkflow", "Updates a media workflow.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			MediaWorkflowID openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
			Name            string            `json:"Name"`
			Topology        *Topology         `json:"Topology"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		w, err := svc.UpdateWorkflow(ctx, tenantID, in.MediaWorkflowID.Int64(), in.Name, in.Topology)
		if err != nil {
			return nil, err
		}
		return map[string]any{"MediaWorkflow": workflowDTO(w)}, nil
	})

	reg("DeleteMediaWorkflow", "Deletes a media workflow.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("MediaWorkflowId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("MediaWorkflowId")
		}
		if err := svc.DeleteWorkflow(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return map[string]any{"MediaWorkflowId": fmt.Sprint(id)}, nil
	})

	list := func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.ListWorkflows(ctx, tenantID, pageNo, pageSize, req.String("Name"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"MediaWorkflowList": workflowList(items), "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	}
	reg("ListMediaWorkflow", "Lists media workflows.", list)
	reg("SearchMediaWorkflow", "Searches media workflows by name.", list)

	state := func(want string) openapi.Handler {
		return func(ctx context.Context, req *openapi.Request) (any, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			id, err := req.Int64("MediaWorkflowId")
			if err != nil {
				return nil, err
			}
			if id == 0 {
				return nil, openapi.MissingParameter("MediaWorkflowId")
			}
			w, err := svc.SetWorkflowState(ctx, tenantID, id, want)
			if err != nil {
				return nil, err
			}
			return map[string]any{"MediaWorkflow": workflowDTO(w)}, nil
		}
	}
	reg("ActivateMediaWorkflow", "Activates a media workflow.", state(WorkflowActive))
	reg("DeactivateMediaWorkflow", "Deactivates a media workflow.", state(WorkflowInactive))

	reg("SubmitMediaWorkflowJob", "Starts a workflow execution.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, trusted, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			MediaWorkflowID openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
			Input           Input             `json:"Input" validate:"required"`
			UserData        string            `json:"UserData"`
			ClientRequestID string            `json:"ClientRequestId"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		exec, err := svc.SubmitWorkflow(ctx, tenantID, trusted, in.MediaWorkflowID.Int64(), in.Input, in.UserData, in.ClientRequestID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"RunId": exec.ID, "MediaWorkflowExecution": exec}, nil
	})

	reg("QueryMediaWorkflowJob", "Queries workflow executions by run id.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		ids, err := idList(req, "RunIds")
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, openapi.MissingParameter("RunIds")
		}
		var out []*WorkflowExecution
		for _, id := range ids {
			e, err := svc.store.GetExecution(ctx, id)
			if err != nil {
				var apiErr *openapi.Error
				if asAPIError(err, &apiErr) && apiErr.Code == "InvalidRunId.NotFound" {
					continue
				}
				return nil, err
			}
			if e.TenantID == tenantID {
				out = append(out, e)
			}
		}
		if out == nil {
			out = []*WorkflowExecution{}
		}
		return map[string]any{"MediaWorkflowExecutionList": out}, nil
	})

	reg("ListMediaWorkflowExecution", "Lists workflow executions.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		wfID, err := req.Int64("MediaWorkflowId")
		if err != nil {
			return nil, err
		}
		items, total, err := svc.store.ListExecutions(ctx, tenantID, wfID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		if items == nil {
			items = []*WorkflowExecution{}
		}
		return map[string]any{"MediaWorkflowExecutionList": items, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})
}

// SubmitWorkflow validates the request and creates a workflow execution.
func (s *Service) SubmitWorkflow(ctx context.Context, tenantID int64, trusted bool, workflowID int64, in Input, userData, clientRequestID string) (*WorkflowExecution, error) {
	if workflowID == 0 {
		return nil, openapi.MissingParameter("MediaWorkflowId")
	}
	if in.Bucket == "" {
		return nil, openapi.MissingParameter("Input.Bucket")
	}
	if in.Object == "" {
		return nil, openapi.MissingParameter("Input.Object")
	}
	if err := storage.ValidateKey(in.Object); err != nil {
		return nil, openapi.InvalidParameter("Input.Object %q is not a valid object key", in.Object)
	}
	wf, err := s.GetOwnedWorkflow(ctx, workflowID, tenantID)
	if err != nil {
		return nil, err
	}
	if wf.State != WorkflowActive {
		return nil, openapi.Conflict("InvalidMediaWorkflow.State", "workflow %d is not active", workflowID)
	}
	b, err := s.AuthorizeBucket(ctx, tenantID, trusted, in.Bucket)
	if err != nil {
		return nil, err
	}
	if err := s.checkInputExists(ctx, b, in.Object); err != nil {
		return nil, err
	}
	if existing, err := s.store.FindExecutionByClientRequestID(ctx, tenantID, clientRequestID); err != nil {
		return nil, err
	} else if existing != nil {
		return existing, nil
	}
	exec := &WorkflowExecution{
		ID: idgen.Hex(16), TenantID: tenantID, WorkflowID: workflowID, State: StateTranscoding,
		Input: in, UserData: userData, ClientRequestID: clientRequestID, Activities: map[string]ActivityState{},
	}
	if err := s.store.CreateExecution(ctx, exec); err != nil {
		return nil, err
	}
	return exec, nil
}

// ---------------------------------------------------------------- runner

// WorkflowRunner advances workflow executions: it submits the activities
// whose dependencies have succeeded and finalizes the run. Like workers it
// is stateless and coordinates through leases in the database.
type WorkflowRunner struct {
	ID       string
	store    *Store
	svc      *Service
	interval time.Duration
	lease    time.Duration
	logger   *slog.Logger
}

func NewWorkflowRunner(id string, store *Store, svc *Service, interval, lease time.Duration, logger *slog.Logger) *WorkflowRunner {
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	if lease <= 0 {
		lease = 15 * time.Second
	}
	return &WorkflowRunner{ID: id, store: store, svc: svc, interval: interval, lease: lease, logger: logger}
}

func (r *WorkflowRunner) Run(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			exec, err := r.store.ClaimExecution(ctx, r.ID, r.lease)
			if err != nil {
				if ctx.Err() == nil {
					r.logger.Error("mps: failed to claim workflow execution", "error", err)
				}
				continue
			}
			if exec == nil {
				continue
			}
			if err := r.advance(ctx, exec); err != nil {
				r.logger.Error("mps: failed to advance workflow execution", "run_id", exec.ID, "error", err)
				_ = r.store.SaveExecution(ctx, exec, true)
			}
		}
	}
}

func topoOrder(t Topology) []string {
	indeg := map[string]int{}
	rev := map[string][]string{}
	for id := range t.Activities {
		indeg[id] = 0
	}
	for node, deps := range t.Dependencies {
		indeg[node] = len(deps)
		for _, d := range deps {
			rev[d] = append(rev[d], node)
		}
	}
	var queue []string
	for id, n := range indeg {
		if n == 0 {
			queue = append(queue, id)
		}
	}
	sort.Strings(queue)
	var order []string
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		order = append(order, n)
		next := rev[n]
		sort.Strings(next)
		for _, m := range next {
			indeg[m]--
			if indeg[m] == 0 {
				queue = append(queue, m)
			}
		}
		sort.Strings(queue)
	}
	return order
}

func (r *WorkflowRunner) advance(ctx context.Context, exec *WorkflowExecution) error {
	wf, err := r.store.GetWorkflow(ctx, exec.WorkflowID)
	if err != nil {
		now := time.Now()
		exec.State, exec.FinishedAt = StateFail, &now
		return r.store.SaveExecution(ctx, exec, true)
	}
	if exec.Activities == nil {
		exec.Activities = map[string]ActivityState{}
	}

	// Refresh activity states from their jobs.
	for id, st := range exec.Activities {
		if st.JobID == "" || Terminal(st.State) || st.State == StateSkipped {
			continue
		}
		job, err := r.store.GetJob(ctx, st.JobID)
		if err != nil {
			st.State, st.Message = StateFail, err.Error()
			exec.Activities[id] = st
			continue
		}
		st.State = job.State
		if Terminal(job.State) {
			now := time.Now()
			st.FinishTime = &now
			st.Code, st.Message = job.Code, job.Message
			st.OutputBucket = job.OutputBucket
			st.OutputObjects = nil
			for _, o := range job.Outputs {
				st.OutputObjects = append(st.OutputObjects, storage.JoinKey(job.OutputLocation, o.OutputObject))
			}
		}
		exec.Activities[id] = st
	}

	allDone, failed := true, false
	for _, id := range topoOrder(wf.Topology) {
		act := wf.Topology.Activities[id]
		st, started := exec.Activities[id]
		if started {
			if !Terminal(st.State) && st.State != StateSkipped {
				allDone = false
				continue
			}
			if st.State != StateSuccess {
				failed = true
			}
			continue
		}
		ready, blocked := true, false
		for _, d := range wf.Topology.Dependencies[id] {
			ds := exec.Activities[d]
			switch {
			case ds.State == StateSuccess:
			case Terminal(ds.State) || ds.State == StateSkipped:
				blocked, ready = true, false
			default:
				ready = false
			}
		}
		if blocked {
			exec.Activities[id] = ActivityState{State: StateSkipped, Message: "a dependency did not succeed"}
			failed = true
			continue
		}
		if !ready {
			allDone = false
			continue
		}
		job, err := r.submitActivity(ctx, exec, id, act, wf.Topology.Dependencies[id])
		if err != nil {
			now := time.Now()
			exec.Activities[id] = ActivityState{State: StateFail, Message: err.Error(), FinishTime: &now}
			failed = true
			r.logger.Warn("mps: workflow activity failed to start", "run_id", exec.ID, "activity", id, "error", err)
			continue
		}
		now := time.Now()
		exec.Activities[id] = ActivityState{JobID: job.ID, State: job.State, StartTime: &now}
		allDone = false
	}
	if allDone {
		now := time.Now()
		exec.FinishedAt = &now
		exec.State = StateSuccess
		if failed {
			exec.State = StateFail
		}
		r.logger.Info("mps: workflow execution finished", "run_id", exec.ID, "state", exec.State)
	}
	return r.store.SaveExecution(ctx, exec, true)
}

func workflowVars(exec *WorkflowExecution, activityID string) map[string]string {
	obj := exec.Input.Object
	base := path.Base(obj)
	return map[string]string{
		"${InputObject}":        obj,
		"${InputObjectNoExt}":   strings.TrimSuffix(obj, path.Ext(obj)),
		"${InputBaseName}":      base,
		"${InputBaseNameNoExt}": strings.TrimSuffix(base, path.Ext(base)),
		"${RunId}":              exec.ID,
		"${ActivityId}":         activityID,
	}
}

func expandVars(s string, vars map[string]string) string {
	for k, v := range vars {
		s = strings.ReplaceAll(s, k, v)
	}
	return s
}

func paramString(params map[string]any, key string) string {
	if v, ok := params[key].(string); ok {
		return v
	}
	return ""
}

func (r *WorkflowRunner) submitActivity(ctx context.Context, exec *WorkflowExecution, id string, act Activity, deps []string) (*Job, error) {
	params := act.Parameters
	if params == nil {
		params = map[string]any{}
	}
	in := Input{Bucket: exec.Input.Bucket, Object: exec.Input.Object}
	if len(deps) > 0 {
		ds := exec.Activities[deps[0]]
		if len(ds.OutputObjects) > 0 {
			in.Object = ds.OutputObjects[0]
		}
		if ds.OutputBucket != "" {
			in.Bucket = ds.OutputBucket
		}
	}
	vars := workflowVars(exec, id)
	var pipelineID int64
	if v, ok := params["PipelineId"]; ok {
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &pipelineID)
	}
	outBucket := paramString(params, "OutputBucket")
	outLocation := paramString(params, "OutputLocation")

	var job *Job
	switch act.Type {
	case JobTypeTranscode:
		raw, err := json.Marshal(params["Outputs"])
		if err != nil {
			return nil, err
		}
		var outs []Output
		if err := json.Unmarshal(raw, &outs); err != nil {
			return nil, fmt.Errorf("activity %q: Parameters.Outputs is not valid: %w", id, err)
		}
		for i := range outs {
			outs[i].OutputObject = expandVars(outs[i].OutputObject, vars)
		}
		jobs, err := r.svc.SubmitJobs(ctx, exec.TenantID, true, SubmitJobsInput{
			Input: in, Outputs: outs, OutputBucket: outBucket, OutputLocation: outLocation,
			PipelineID: pipelineID, UserData: exec.UserData, Priority: 0,
		})
		if err != nil {
			return nil, err
		}
		job = jobs[0]
	case JobTypeSnapshot:
		raw, err := json.Marshal(params["SnapshotConfig"])
		if err != nil {
			return nil, err
		}
		var sc SnapshotConfig
		if err := json.Unmarshal(raw, &sc); err != nil {
			return nil, fmt.Errorf("activity %q: Parameters.SnapshotConfig is not valid: %w", id, err)
		}
		sc.OutputObject = expandVars(sc.OutputObject, vars)
		job, err = r.svc.SubmitSnapshotJob(ctx, exec.TenantID, true, struct {
			Input           Input
			SnapshotConfig  SnapshotConfig
			OutputBucket    string
			OutputLocation  string
			PipelineID      int64
			UserData        string
			ClientRequestID string
			Priority        int
		}{Input: in, SnapshotConfig: sc, OutputBucket: outBucket, OutputLocation: outLocation, PipelineID: pipelineID, UserData: exec.UserData})
		if err != nil {
			return nil, err
		}
	default:
		var ac *ffmpeg.AnalysisConfig
		if v, ok := params["AnalysisConfig"]; ok {
			raw, _ := json.Marshal(v)
			var c ffmpeg.AnalysisConfig
			if json.Unmarshal(raw, &c) == nil {
				ac = &c
			}
		}
		var err error
		job, err = r.svc.SubmitSimpleJob(ctx, exec.TenantID, true, act.Type, struct {
			Input           Input
			AnalysisConfig  *ffmpeg.AnalysisConfig
			PipelineID      int64
			UserData        string
			ClientRequestID string
			Priority        int
		}{Input: in, AnalysisConfig: ac, PipelineID: pipelineID, UserData: exec.UserData})
		if err != nil {
			return nil, err
		}
	}
	if err := r.store.SetJobWorkflow(ctx, job.ID, exec.ID, id); err != nil {
		return nil, err
	}
	job.WorkflowExecutionID, job.WorkflowNodeID = exec.ID, id
	return job, nil
}
