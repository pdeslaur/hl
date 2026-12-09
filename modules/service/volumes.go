package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/storage/nfs"
)

// Volumes mirrors #Container.volumes, in the spec's order.
type Volumes []Volume

// Volume is a mount target and its source: Value as the spec gives it, or,
// for a directory of a NAS share, where the host mounts it, with ":ro" when
// read-only.
type Volume struct {
	Key, Value string
	// NFS is the share's directory, if the source is one.
	NFS *nfs.Ref
}

// UnmarshalJSON decodes an object of sources, keeping its key order.
func (vs *Volumes) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("want an object of volumes, got %s", b)
	}
	*vs = nil
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		var p nfs.Path
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("%v: %w", t, err)
		}
		v := Volume{Key: t.(string), Value: p.Dir, NFS: p.NFS}
		if p.NFS != nil && p.NFS.RO {
			v.Value += ":ro"
		}
		*vs = append(*vs, v)
	}
	_, err := dec.Token()
	return err
}

// volumeShares returns the NAS shares the service's containers mount, by
// name, each once, sorted. A facet's share, such as a backup repository's,
// isn't one: the pod never mounts it.
func (s *Service) volumeShares() []string {
	var shares []string
	for _, n := range s.containerNames() {
		for _, v := range s.Containers[n].Volumes {
			if v.NFS != nil {
				shares = append(shares, v.NFS.Share)
			}
		}
	}
	slices.Sort(shares)
	return slices.Compact(shares)
}

// shares returns the NAS shares the service's volumes and facets use.
func (s *Service) shares() []nfs.Ref {
	var refs []nfs.Ref
	for _, n := range s.containerNames() {
		for _, v := range s.Containers[n].Volumes {
			if v.NFS != nil {
				refs = append(refs, *v.NFS)
			}
		}
	}
	for _, f := range s.Facets {
		if sh, ok := modules.Find[nfs.Sharer]([]modules.Facet{f}); ok {
			refs = append(refs, sh.Shares()...)
		}
	}
	return refs
}
