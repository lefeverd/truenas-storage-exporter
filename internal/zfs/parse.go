// Package zfs reads the capacity of ZFS pools and datasets from `zpool list -Hp` and
// `zfs list -Hp`: tab-separated, one line per pool or dataset, exact numbers, `-` for a value
// that doesn't apply.
package zfs

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Pool is one line of `zpool list -Hp -o name,size,alloc,free,frag`. A nil value was `-`
// (e.g. an unavailable pool, or fragmentation unknown).
type Pool struct {
	Name      string
	Size      *float64
	Allocated *float64
	Free      *float64
	// Fragmentation is a ratio (0–1); zpool prints a percentage.
	Fragmentation *float64
}

// PoolArgs are the arguments ParsePools expects zpool to have been run with.
var PoolArgs = []string{"list", "-Hp", "-o", "name,size,alloc,free,frag"}

// ParsePools parses the output of zpool run with PoolArgs.
func ParsePools(out []byte) ([]Pool, error) {
	var pools []Pool
	err := eachLine(out, 5, func(f []string) error {
		p := Pool{Name: f[0]}
		var err error
		if p.Size, err = parseValue(f[1]); err != nil {
			return err
		}
		if p.Allocated, err = parseValue(f[2]); err != nil {
			return err
		}
		if p.Free, err = parseValue(f[3]); err != nil {
			return err
		}
		if p.Fragmentation, err = parseValue(f[4]); err != nil {
			return err
		}
		if p.Fragmentation != nil {
			*p.Fragmentation /= 100
		}
		pools = append(pools, p)
		return nil
	})
	return pools, err
}

// eachLine calls fn with the tab-separated fields of each non-empty line of out, each of which
// must have exactly n fields.
func eachLine(out []byte, n int, fn func(fields []string) error) error {
	for i, line := range bytes.Split(out, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		fields := strings.Split(string(line), "\t")
		if len(fields) != n {
			return fmt.Errorf("line %d: want %d tab-separated fields, got %d: %q", i+1, n, len(fields), line)
		}
		if err := fn(fields); err != nil {
			return fmt.Errorf("line %d: %w: %q", i+1, err, line)
		}
	}
	return nil
}

// parseValue parses an exact number as printed with -p; `-` gives nil.
func parseValue(s string) (*float64, error) {
	if s == "-" {
		return nil, nil
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("not a number: %q", s)
	}
	f := float64(v)
	return &f, nil
}

// Dataset is one line of `zfs list -Hp` run with DatasetArgs. A nil value was `-`; a nil
// Quota or Refquota also means none is set (printed as 0).
type Dataset struct {
	// Name is the full dataset name, e.g. "main/backups/host-a".
	Name string
	// Pool is the first component of Name.
	Pool string
	// Type is "filesystem" or "volume".
	Type            string
	Used            *float64
	Available       *float64
	Referenced      *float64
	UsedBySnapshots *float64
	UsedByChildren  *float64
	Quota           *float64
	Refquota        *float64
}

// DatasetArgs are the arguments ParseDatasets expects zfs to have been run with.
var DatasetArgs = []string{"list", "-Hp", "-t", "filesystem,volume", "-o",
	"name,type,used,avail,refer,usedbysnapshots,usedbychildren,quota,refquota"}

// ParseDatasets parses the output of zfs run with DatasetArgs.
func ParseDatasets(out []byte) ([]Dataset, error) {
	var datasets []Dataset
	err := eachLine(out, 9, func(f []string) error {
		pool, _, _ := strings.Cut(f[0], "/")
		d := Dataset{Name: f[0], Pool: pool, Type: f[1]}
		for i, v := range []**float64{&d.Used, &d.Available, &d.Referenced, &d.UsedBySnapshots, &d.UsedByChildren, &d.Quota, &d.Refquota} {
			var err error
			if *v, err = parseValue(f[2+i]); err != nil {
				return err
			}
		}
		if d.Quota != nil && *d.Quota == 0 {
			d.Quota = nil
		}
		if d.Refquota != nil && *d.Refquota == 0 {
			d.Refquota = nil
		}
		datasets = append(datasets, d)
		return nil
	})
	return datasets, err
}
