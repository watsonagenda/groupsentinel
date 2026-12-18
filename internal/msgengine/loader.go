package msgengine

import (
	"encoding/json"
	"path/filepath"
)

func loaderSource(p Paths) string {
	return `const path = require('node:path');
const { pathToFileURL } = require('node:url');
(async () => {
    await import(pathToFileURL(path.join(__dirname, '` + engineDirName + `/` + loaderEntryFile + `')).href);
})();
`
}

func mainToLoader(qqAppDir, documents string) (string, error) {
	rel, err := filepath.Rel(
		filepath.Join(qqAppDir, "Contents", "Resources", "app"),
		filepath.Join(documents, loaderName),
	)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func patchedPackage(raw []byte, main string) []byte {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return raw
	}
	value["main"] = main
	out, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return raw
	}
	return append(out, '\n')
}
