// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	"github.com/distribution/reference"
	"github.com/opencontainers/go-digest"
)

// Image is the list representation of an image (#42). Keep in sync with api/openapi.yaml.
type Image struct {
	// Name is the full reference as stored in containerd, e.g. docker.io/library/nginx:1.27.
	Name string `json:"name"`
	// Repository and Tag are empty for images stored under a digest only (dangling).
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	// Digest is the target (index or manifest) digest; images sharing it are the same image.
	Digest    string    `json:"digest"`
	CreatedAt time.Time `json:"createdAt"`
	// Platforms are the platforms whose content is in the store, e.g. linux/amd64.
	Platforms []string `json:"platforms"`
	// Size is the unpacked size on disk (snapshots); ContentSize the stored blobs.
	Size        int64 `json:"size"`
	ContentSize int64 `json:"contentSize"`
	// Namespace is the containerd namespace of the image.
	Namespace string `json:"namespace"`
	// Containers is the number of containers of the namespace created from this image.
	Containers int               `json:"containers"`
	Labels     map[string]string `json:"labels"`
}

// Images covers image operations of an environment.
type Images interface {
	// List returns the images of a namespace sorted by name.
	List(ctx context.Context, namespace string) ([]Image, error)
	// Scan scans an image (by name or digest) for vulnerabilities with Trivy (#48, ADR-0067).
	Scan(ctx context.Context, namespace, ref string, opts ScanOptions, out io.Writer) (ScanReport, error)
	// Pull pulls an image, writing terminal progress to out (#43).
	Pull(ctx context.Context, namespace, ref string, opts PullOptions, out io.Writer) error
	// Tag adds target as a reference to source (#44).
	Tag(ctx context.Context, namespace, source, target string) error
	// Remove removes an image reference; force as in `nerdctl rmi -f` (#44).
	Remove(ctx context.Context, namespace, ref string, force bool) error
	// Push pushes an image, writing terminal progress to out (#44).
	Push(ctx context.Context, namespace, ref string, opts PushOptions, out io.Writer) error
	// History returns the build steps and layer sizes of an image (#47).
	History(ctx context.Context, namespace, name string) ([]HistoryEntry, error)
	// RemoteDigest resolves a tag in its registry without pulling (#53).
	RemoteDigest(ctx context.Context, ref string) (string, error)
	// CheckSave verifies the images of an archive exist; Save writes them as a tar archive
	// and Load imports one (#46).
	CheckSave(ctx context.Context, namespace string, names []string) error
	Save(ctx context.Context, namespace string, names []string, w io.Writer) error
	Load(ctx context.Context, namespace string, r io.Reader) ([]string, error)
	// Build builds an image from a context directory with nerdctl and BuildKit (#45); it
	// writes terminal output to out. BuilderStatus tells whether BuildKit is available.
	Build(ctx context.Context, namespace, dir string, opts BuildOptions, out io.Writer) error
	BuilderStatus(ctx context.Context, namespace string) BuilderStatus
}

// Images returns image operations of the local containerd.
func (c *Client) Images() Images { return clientImages{c} }

type clientImages struct{ c *Client }

// imageDigestLabel is the container label nerdctl 2.4+ records with the image target digest at
// creation time (labels.ImageDigest; not defined by nerdctl 2.3, ADR-0017).
const imageDigestLabel = "nerdctl/image-digest"

// List reads images with the containerd client directly, the same way in every nerdctl build
// (#42): sizes in bytes for all platforms in the store, and the number of containers using each
// image (by the digest label, or by image name for containers without it).
func (ci clientImages) List(ctx context.Context, namespace string) ([]Image, error) {
	cl, err := ci.c.conn()
	if err != nil {
		return nil, err
	}
	ctx = namespaces.WithNamespace(ctx, namespace)
	list, err := cl.ImageService().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list images: %w", classify(err))
	}
	used, err := imagesInUse(ctx, cl, list)
	if err != nil {
		return nil, err
	}

	// Details depend on the digest only: describe each digest once, reusing recent results
	// (ADR-0029); tags of one image share them.
	details := map[digest.Digest]imageDetails{}
	var todo []images.Image
	for _, img := range list {
		d := img.Target.Digest
		if _, seen := details[d]; seen {
			continue
		}
		if cached, ok := ci.c.images.get(namespace, d.String()); ok {
			details[d] = cached
			continue
		}
		details[d] = imageDetails{}
		todo = append(todo, img)
	}
	var mu sync.Mutex
	failed := map[digest.Digest]bool{}
	sem := make(chan struct{}, listConcurrency)
	var wg sync.WaitGroup
	for _, img := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			d, err := imageDetailsOf(ctx, cl, img)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed[img.Target.Digest] = true // removed while listing: skip
				return
			}
			details[img.Target.Digest] = d
			ci.c.images.put(namespace, img.Target.Digest.String(), d)
		}()
	}
	wg.Wait()

	out := make([]Image, 0, len(list))
	for _, img := range list {
		if failed[img.Target.Digest] {
			continue
		}
		item := describeImage(img, details[img.Target.Digest])
		item.Containers = used[img.Target.Digest]
		out = append(out, item)
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// describeImage combines an image record with the details of its digest.
func describeImage(img images.Image, d imageDetails) Image {
	out := Image{
		Name:        img.Name,
		Digest:      img.Target.Digest.String(),
		CreatedAt:   img.CreatedAt.UTC(),
		Platforms:   append([]string{}, d.Platforms...),
		Labels:      img.Labels,
		ContentSize: d.ContentSize,
		Size:        d.Size,
	}
	if out.Labels == nil {
		out.Labels = map[string]string{}
	}
	out.Repository, out.Tag = splitReference(img.Name)
	return out
}

// imageDetailsOf reads the platforms whose content is in the store and the content and
// unpacked sizes of an image.
func imageDetailsOf(ctx context.Context, cl *containerd.Client, img images.Image) (imageDetails, error) {
	store := cl.ContentStore()
	out := imageDetails{Platforms: []string{}}
	all, err := images.Platforms(ctx, store, img.Target)
	if err != nil && !errdefs.IsNotFound(err) {
		return imageDetails{}, err
	}
	seen := map[string]bool{}
	for _, p := range all {
		if p.OS == "unknown" {
			continue // BuildKit attestation manifests (provenance, SBOM)
		}
		name := platforms.Format(platforms.Normalize(p))
		if seen[name] {
			continue
		}
		seen[name] = true
		// An index lists every platform; only those whose content was pulled are on disk.
		available, _, _, missing, err := images.Check(ctx, store, img.Target, platforms.Only(p))
		if err == nil && available && len(missing) == 0 {
			out.Platforms = append(out.Platforms, name)
		}
	}
	sort.Strings(out.Platforms)

	stored := containerd.NewImageWithPlatform(cl, img, platforms.All)
	if out.ContentSize, err = stored.Usage(ctx); err != nil {
		return imageDetails{}, err
	}
	withSnapshots, err := stored.Usage(ctx, containerd.WithSnapshotUsage())
	if err != nil {
		return imageDetails{}, err
	}
	out.Size = withSnapshots - out.ContentSize
	return out, nil
}

// splitReference returns repository and tag of a stored image name. Names that are only a digest
// (dangling images, CRI config IDs) have neither; digest references keep the repository.
func splitReference(name string) (repo, tag string) {
	if _, err := digest.Parse(name); err == nil {
		return "", "" // "sha256:…" would otherwise parse as repository "sha256" with a tag
	}
	ref, err := reference.ParseNormalizedNamed(name)
	if err != nil {
		return "", ""
	}
	repo = reference.FamiliarName(ref)
	if t, ok := ref.(reference.Tagged); ok {
		tag = t.Tag()
	}
	return repo, tag
}

// imagesInUse counts containers per image target digest. Containers created by nerdctl 2.4+
// carry the digest they were created from; others are matched by image name, so a tag moved to
// another image attributes them to the new one (as nerdctl 2.3 does).
func imagesInUse(ctx context.Context, cl *containerd.Client, list []images.Image) (map[digest.Digest]int, error) {
	byName := make(map[string]digest.Digest, len(list))
	for _, img := range list {
		byName[img.Name] = img.Target.Digest
	}
	containers, err := cl.Containers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", classify(err))
	}
	used := map[digest.Digest]int{}
	for _, c := range containers {
		info, err := c.Info(ctx, containerd.WithoutRefreshedMetadata)
		if err != nil {
			continue // removed while listing
		}
		if d, err := digest.Parse(strings.TrimSpace(info.Labels[imageDigestLabel])); err == nil {
			used[d]++
			continue
		}
		if d, ok := byName[info.Image]; ok {
			used[d]++
		}
	}
	return used, nil
}
