package web

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobCompleted = "completed"
	JobFailed    = "failed"
)

type Job struct {
	ID         string            `json:"id"`
	Type       string            `json:"type"`
	Status     string            `json:"status"`
	RunID      string            `json:"run_id,omitempty"`
	IdeaID     string            `json:"idea_id,omitempty"`
	StartedAt  string            `json:"started_at,omitempty"`
	FinishedAt string            `json:"finished_at,omitempty"`
	Error      string            `json:"error,omitempty"`
	Message    string            `json:"message,omitempty"`
	Artifacts  map[string]string `json:"artifacts,omitempty"`
}

type JobStore struct {
	mu       sync.Mutex
	next     int
	jobs     map[string]Job
	active   map[string]bool
	storeDir string
}

func NewJobStore(storeDir ...string) *JobStore {
	s := &JobStore{jobs: map[string]Job{}, active: map[string]bool{}}
	if len(storeDir) > 0 {
		s.storeDir = storeDir[0]
		_ = s.load()
	}
	return s
}

func (s *JobStore) Start(ctx context.Context, typ, runID, ideaID string, work func(context.Context) (string, map[string]string, error)) Job {
	s.mu.Lock()
	s.next++
	id := fmt.Sprintf("job-%06d", s.next)
	started := time.Now().Format(time.RFC3339Nano)
	job := Job{ID: id, Type: typ, Status: JobRunning, RunID: runID, IdeaID: ideaID, StartedAt: started, Artifacts: map[string]string{}}
	s.jobs[id] = job
	s.active[id] = true
	s.persistLocked(job)
	s.mu.Unlock()

	jobCtx := context.WithoutCancel(ctx)
	go func() {
		message, artifacts, err := work(jobCtx)
		s.mu.Lock()
		defer s.mu.Unlock()
		current := s.jobs[id]
		current.FinishedAt = time.Now().Format(time.RFC3339Nano)
		if artifacts != nil {
			current.Artifacts = artifacts
		}
		current.Message = message
		if err != nil {
			current.Status = JobFailed
			current.Error = err.Error()
		} else {
			current.Status = JobCompleted
		}
		s.jobs[id] = current
		delete(s.active, id)
		s.persistLocked(current)
	}()
	return job
}

func (s *JobStore) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	return job, ok
}

func (s *JobStore) SetArtifact(id, key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return
	}
	if job.Artifacts == nil {
		job.Artifacts = map[string]string{}
	}
	job.Artifacts[key] = value
	s.jobs[id] = job
	s.persistLocked(job)
}

func (s *JobStore) List() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs := make([]Job, 0, len(s.jobs))
	for _, job := range s.jobs {
		jobs = append(jobs, job)
	}
	sort.SliceStable(jobs, func(i, j int) bool {
		return jobs[i].StartedAt > jobs[j].StartedAt
	})
	return jobs
}

func (s *JobStore) ActiveRunJob(runID string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.active {
		job := s.jobs[id]
		if job.RunID == runID && job.Status == JobRunning {
			return job, true
		}
	}
	return Job{}, false
}

func (s *JobStore) load() error {
	if strings.TrimSpace(s.storeDir) == "" {
		return nil
	}
	entries, err := os.ReadDir(s.storeDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.storeDir, entry.Name()))
		if err != nil {
			continue
		}
		var job Job
		if err := json.Unmarshal(data, &job); err != nil || job.ID == "" {
			continue
		}
		if job.Status == JobRunning || job.Status == JobQueued {
			job.Status = JobFailed
			job.Error = "job was interrupted because the Argora web server restarted"
			job.FinishedAt = time.Now().Format(time.RFC3339Nano)
		}
		s.jobs[job.ID] = job
		if n, ok := strings.CutPrefix(job.ID, "job-"); ok {
			if parsed, err := strconv.Atoi(n); err == nil && parsed > s.next {
				s.next = parsed
			}
		}
		s.persistLocked(job)
	}
	return nil
}

func (s *JobStore) persistLocked(job Job) {
	if strings.TrimSpace(s.storeDir) == "" {
		return
	}
	if err := os.MkdirAll(s.storeDir, 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	_ = os.WriteFile(filepath.Join(s.storeDir, job.ID+".json"), data, 0o644)
}

type RunLocks struct {
	mu   sync.Mutex
	busy map[string]string
}

func NewRunLocks() *RunLocks {
	return &RunLocks{busy: map[string]string{}}
}

func (l *RunLocks) TryLock(runID, jobType string) (func(), bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, ok := l.busy[runID]; ok {
		return nil, false, existing
	}
	l.busy[runID] = jobType
	return func() {
		l.mu.Lock()
		delete(l.busy, runID)
		l.mu.Unlock()
	}, true, ""
}
