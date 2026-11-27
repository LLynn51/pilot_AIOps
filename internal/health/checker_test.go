package health

import (
	"context"
	"errors"
	"testing"
)

func TestReportReadyWithoutDependencies(t *testing.T) {
	report := NewChecker("pilot-api").Report(context.Background())
	if !report.Ready || report.Status != "ok" || report.Checks == nil {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestReportNotReadyWhenDependencyFails(t *testing.T) {
	checker := NewChecker("pilot-api", Dependency{
		Name: "database",
		Check: func(context.Context) error {
			return errors.New("connection string must stay private")
		},
	})

	report := checker.Report(context.Background())
	if report.Ready || report.Status != "not_ready" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Checks) != 1 || report.Checks[0].Status != "unavailable" {
		t.Fatalf("unexpected checks: %+v", report.Checks)
	}
}
