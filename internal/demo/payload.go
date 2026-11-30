package demo

import (
	"context"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/report"
)

// Payload is the data the demo page plays: the sample stack and a recorded apply of it. The
// page plays the frames itself from the moment it loads, so every visit, and every refresh,
// watches the apply from the start. speed divides the time between frames (1 is real time).
// The hosted demo and `infraglass demo` both serve it.
func Payload(version string, now time.Time, speed float64) (report.Payload, error) {
	if speed <= 0 {
		speed = 1
	}
	snap, err := Source{}.Load(context.Background(), inventory.Options{Now: func() time.Time { return now }})
	if err != nil {
		return report.Payload{}, err
	}
	frames, err := Frames(now, 40)
	if err != nil {
		return report.Payload{}, err
	}
	for i := range frames {
		frames[i].At = int64(float64(frames[i].At) / speed)
	}
	return report.Payload{
		Info: report.Info{
			Version: version, Label: snap.Label, Masked: true, Live: true,
			Static: report.ModeDemo, Generated: now.Truncate(time.Second),
		},
		Snapshot: snap,
		Frames:   frames,
	}, nil
}
