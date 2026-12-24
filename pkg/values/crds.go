// SPDX-License-Identifier: Apache-2.0

package values

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"helm.sh/helm/v4/pkg/chart/common"
	"helm.sh/helm/v4/pkg/chart/loader/archive"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	chartv2util "helm.sh/helm/v4/pkg/chart/v2/util"
)

// RenderEmbeddedChartCRDs loads an embedded Helm chart, processes its
// dependency conditions against vals, and returns the concatenated YAML
// manifests of all CRDs from crds/ directories in the chart and its enabled
// subcharts. Gardener's RenderEmbeddedFS omits crds/ directories by design.
func RenderEmbeddedChartCRDs(chartFS fs.FS, chartPath string, vals map[string]any) ([]byte, error) {
	prefix := strings.TrimSuffix(path.Clean(chartPath), "/") + "/"
	var files []*archive.BufferedFile
	err := fs.WalkDir(chartFS, chartPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(chartFS, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, prefix)
		files = append(files, &archive.BufferedFile{
			Name: rel,
			Data: data,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk embedded chart %q: %w", chartPath, err)
	}

	ch, err := loader.LoadFiles(files)
	if err != nil {
		return nil, fmt.Errorf("load embedded chart %q: %w", chartPath, err)
	}

	mergedVals := common.Values(vals)
	if err := chartv2util.ProcessDependencies(ch, mergedVals); err != nil {
		return nil, fmt.Errorf("process dependencies for chart %q: %w", chartPath, err)
	}

	crds := ch.CRDObjects()
	sort.Slice(crds, func(i, j int) bool {
		return crds[i].Filename < crds[j].Filename
	})

	var buf bytes.Buffer
	for _, crd := range crds {
		if crd.File == nil || len(bytes.TrimSpace(crd.File.Data)) == 0 {
			continue
		}
		if buf.Len() > 0 {
			buf.WriteString("\n---\n")
		}
		buf.Write(crd.File.Data)
		if !bytes.HasSuffix(crd.File.Data, []byte("\n")) {
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes(), nil
}
