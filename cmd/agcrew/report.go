package main

import "os"

// Use the same records as wake. A legacy record with no owner is not
// evidence that this owner controls that session on a shared server.
func reportAgents(serverURL, ownerID string) []string {
	if ownerID == "" {
		return nil
	}
	var names []string
	for _, r := range knownAgents(serverURL, ownerID) {
		if r.OwnerID != ownerID || r.SessionKey == "" {
			continue
		}
		if info, err := os.Stat(r.Directory); err == nil && info.IsDir() || r.alive() {
			names = append(names, r.Codename)
		}
	}
	return names
}
