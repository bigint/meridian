package agent

import "time"

const (
	dropSlots   = 60
	dropMinutes = 60
)

type bucket struct {
	Minute int64
	Rows   int64
}

// drops counts rows dropped in each of the last 60 minutes.
type drops struct {
	Buckets [dropSlots]bucket
}

func (d *drops) Count(rows int64) {
	if rows <= 0 {
		return
	}
	minute := nowMinute()
	slot := &d.Buckets[slotOf(minute)]
	if slot.Minute != minute {
		*slot = bucket{Minute: minute}
	}
	slot.Rows += rows
}

func (d *drops) LastHour() int64 {
	minute := nowMinute()
	var total int64
	for _, slot := range d.Buckets {
		if minute-slot.Minute < dropMinutes {
			total += slot.Rows
		}
	}
	return total
}

func nowMinute() int64 {
	seconds := time.Now().Unix()
	minute := seconds / 60
	if seconds%60 < 0 {
		minute--
	}
	return minute
}

func slotOf(minute int64) int {
	slot := minute % dropMinutes
	if slot < 0 {
		slot += dropMinutes
	}
	return int(slot)
}
