package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type statusTask struct {
	ID         string `json:"id"`
	Title      string `json:"title,omitempty"`
	Status     string `json:"status"`
	Revision   int    `json:"revision"`
	LastResult string `json:"last_result,omitempty"`
	Category   string `json:"failure_category,omitempty"`
}
type statusSummary struct {
	State         string      `json:"state"`
	Active        bool        `json:"active"`
	PID           int         `json:"pid,omitempty"`
	OtherConfig   string      `json:"other_config,omitempty"`
	OtherInstance bool        `json:"other_instance,omitempty"`
	Task          *statusTask `json:"task,omitempty"`
	Attempts      int         `json:"attempts"`
	Done          int         `json:"done_steps"`
	Pending       int         `json:"pending_steps"`
	Decision      bool        `json:"decision_required"`
	Reason        string      `json:"stop_reason,omitempty"`
	Question      string      `json:"question,omitempty"`
	Input         int64       `json:"input_tokens"`
	Output        int64       `json:"output_tokens"`
}

func (r *runner) writeStatusJSON(w io.Writer, active *instance) error {
	q := r.queue
	s := statusSummary{State: "idle", Attempts: q.Attempts, Input: q.InputTokens, Output: q.OutputTokens}
	if active != nil {
		s.Active = matchesInstance(active, r.cfg, r.cfgAbsPath)
		s.OtherInstance = !s.Active
		if s.OtherInstance && active.Config != "" {
			s.OtherConfig = filepath.Base(active.Config)
		}
		if s.Active {
			s.PID = active.PID
			s.State = "running"
		}
	}
	var current *Cell
	for _, c := range q.Cells {
		if c.Kind == "agent" || c.Kind == "run" {
			switch c.Status {
			case "done":
				s.Done++
			case "pending", "red":
				s.Pending++
			}
		}
		if current == nil && (c.Status == "running" || c.Status == "measuring" || c.Status == "blocked" || c.Status == "pending" || c.Status == "red") {
			current = c
		}
	}
	if q.Goal != nil && q.Goal.Achieved {
		s.State = "completed"
		current = nil
	} else if current != nil {
		s.Task = &statusTask{ID: current.ID, Status: current.Status, Revision: current.Revision, LastResult: current.LastResult, Category: current.Category}
		if r.cfg.progressOptions().Titles {
			s.Task.Title = progressText(current.Title, 72)
		}
		if current.Status == "blocked" {
			s.State = "blocked"
			s.Reason = "blocked-head"
		} else if !s.Active {
			s.State = "paused"
		}
	} else if !s.Active && q.Goal == nil && len(q.Cells) > 0 {
		s.State = "completed"
	}
	if !s.Active && s.State != "completed" {
		f, err := os.Open(filepath.Join(r.workdir, "NEEDS-ATTENTION.md"))
		if err == nil {
			defer f.Close()
			scanner := bufio.NewScanner(io.LimitReader(f, 512))
			for scanner.Scan() {
				if value, ok := strings.CutPrefix(scanner.Text(), "原因："); ok && pushName.MatchString(value) {
					s.Reason = value
					if s.State != "blocked" && s.State != "completed" {
						s.State = "stopped"
					}
					break
				}
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if s.Reason != "" {
		s.Question = decisionQuestion(s.Reason)
		s.Decision = s.Question != ""
	}
	return json.NewEncoder(w).Encode(s)
}
