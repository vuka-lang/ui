package host

import "fmt"

// A manifest's "assets" is a directory of static files the host ships —
// images, fonts, icons, a robots.txt, what its stylesheet's url()s name —
// absolute or relative to the engine's working directory. The engine serves
// its files at the root as a Go app's static mount serves its directory's,
// under the same rules; page routes, endpoints and the engine's own paths
// win over a file at the same path. "": none.

// decodeAssets is the manifest's "assets": absent, none; present, a
// directory's path, not empty.
func decodeAssets(raw *string) (string, error) {
	if raw == nil {
		return "", nil
	}
	if *raw == "" {
		return "", fmt.Errorf("host: manifest: \"assets\": an empty path (leave the key out for no assets)")
	}
	return *raw, nil
}
