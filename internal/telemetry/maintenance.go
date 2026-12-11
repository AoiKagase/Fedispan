package telemetry

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

const (
	MaintenanceActor = iota
	MaintenanceMembership
	MaintenanceExpiry
	MaintenanceRetention
	MaintenanceSampling
)

var maintenanceNames = [...]string{"actor", "membership", "expiry", "retention", "sampling"}
var maintenanceRuns [len(maintenanceNames)]atomic.Uint64
var maintenanceErrors [len(maintenanceNames)]atomic.Uint64
var maintenanceDuration [len(maintenanceNames)]Histogram

func ObserveMaintenance(kind int, elapsed time.Duration, err error) {
	if kind < 0 || kind >= len(maintenanceNames) {
		return
	}
	maintenanceRuns[kind].Add(1)
	if err != nil {
		maintenanceErrors[kind].Add(1)
	}
	maintenanceDuration[kind].Observe(elapsed)
}

func writeMaintenance(w io.Writer) {
	for kind, name := range maintenanceNames {
		fmt.Fprintf(w, "fedispan_maintenance_cycles_total{kind=%q} %d\n", name, maintenanceRuns[kind].Load())
		fmt.Fprintf(w, "fedispan_maintenance_errors_total{kind=%q} %d\n", name, maintenanceErrors[kind].Load())
		maintenanceDuration[kind].writeSamples(w, "fedispan_maintenance_seconds", fmt.Sprintf("kind=%q", name))
	}
}
