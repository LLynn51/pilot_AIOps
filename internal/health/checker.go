package health

import "context"

type Dependency struct {
	Name  string
	Check func(context.Context) error
}

type CheckResult struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type Report struct {
	Service string        `json:"service"`
	Status  string        `json:"status"`
	Ready   bool          `json:"ready"`
	Checks  []CheckResult `json:"checks"`
}

type Checker struct {
	service      string
	dependencies []Dependency
}

func NewChecker(service string, dependencies ...Dependency) *Checker {
	return &Checker{service: service, dependencies: dependencies}
}

// Report checks every required dependency. It exposes only names and states,
// never raw connection errors or credentials.
func (c *Checker) Report(ctx context.Context) Report {
	report := Report{
		Service: c.service,
		Status:  "ok",
		Ready:   true,
		Checks:  make([]CheckResult, 0, len(c.dependencies)),
	}

	for _, dependency := range c.dependencies {
		result := CheckResult{Name: dependency.Name, Status: "ok"}
		if dependency.Check == nil || dependency.Check(ctx) != nil {
			result.Status = "unavailable"
			report.Status = "not_ready"
			report.Ready = false
		}
		report.Checks = append(report.Checks, result)
	}

	return report
}
