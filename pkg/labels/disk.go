package labels

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var stickyNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

func ParseDisk(v string) (Disk, error) {
	parts := strings.Split(strings.ToLower(v), ":")
	size, err := unitInt(parts[0], "gib", "gb", "g")
	if err != nil {
		return Disk{}, fmt.Errorf("disk size %q: %w", parts[0], err)
	}
	d := Disk{SizeGiB: size}
	for _, p := range parts[1:] {
		switch {
		case p == "":
			return Disk{}, fmt.Errorf("disk %q has an empty part", v)
		case strings.HasSuffix(p, "iops"):
			if d.IOPS != 0 {
				return Disk{}, fmt.Errorf("disk %q sets iops twice", v)
			}
			d.IOPS, err = unitInt(p, "iops")
		case strings.HasSuffix(p, "mbps"), strings.HasSuffix(p, "mbs"):
			if d.ThroughputMBs != 0 {
				return Disk{}, fmt.Errorf("disk %q sets throughput twice", v)
			}
			d.ThroughputMBs, err = unitInt(p, "mbps", "mbs")
		case d.Type == "" && p[0] >= 'a' && p[0] <= 'z':
			d.Type = p
		default:
			return Disk{}, fmt.Errorf("disk part %q: want a type, <n>mbps or <n>iops", p)
		}
		if err != nil {
			return Disk{}, fmt.Errorf("disk part %q: %w", p, err)
		}
	}
	return d, nil
}

func (d Disk) String() string {
	if d.SizeGiB <= 0 {
		return ""
	}
	out := strconv.Itoa(d.SizeGiB)
	if d.Type != "" {
		out += ":" + d.Type
	}
	if d.ThroughputMBs > 0 {
		out += ":" + strconv.Itoa(d.ThroughputMBs) + "mbps"
	}
	if d.IOPS > 0 {
		out += ":" + strconv.Itoa(d.IOPS) + "iops"
	}
	return out
}

func ParseSticky(v string) (*Sticky, error) {
	s := &Sticky{Name: "default"}
	if head, rest, ok := strings.Cut(v, ":"); ok && stickyNameRE.MatchString(head) {
		s.Name, v = head, rest
	}
	d, err := ParseDisk(v)
	if err != nil {
		return nil, err
	}
	s.Disk = d
	return s, nil
}

func (s *Sticky) String() string {
	if s == nil || s.SizeGiB <= 0 {
		return ""
	}
	return s.Name + ":" + s.Disk.String()
}

func unitInt(v string, units ...string) (int, error) {
	for _, u := range units {
		if n, ok := strings.CutSuffix(v, u); ok {
			v = n
			break
		}
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, fmt.Errorf("%d is not positive", n)
	}
	return n, nil
}
