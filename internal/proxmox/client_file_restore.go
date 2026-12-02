package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// FileRestoreEntry is one file or directory of a backup, as pve-storage's
// file-restore list answers it (API2/Storage/FileRestore.pm list): filepath is
// the entry's path in base64, the form the next list and a download take.
type FileRestoreEntry struct {
	Filepath string   `json:"filepath"`
	Type     string   `json:"type"`
	Text     string   `json:"text"`
	Leaf     FlexBool `json:"leaf"`
	Size     *int64   `json:"size,omitempty"`
	Mtime    *int64   `json:"mtime,omitempty"`
}

// fileRestorePath is the node's file-restore route of one storage.
func fileRestorePath(node, storage, op string, q url.Values) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validatePathSegment("storage", storage); err != nil {
		return "", err
	}
	return "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/file-restore/" + op + "?" + q.Encode(), nil
}

// FileRestoreList lists the directory filepath ("/" for the top, else base64) of
// a PBS backup volume (GET …/file-restore/list). Proxmox waits up to 25 s for
// the restore VM a VM backup needs, and answers 503 while it is not ready.
func (c *Client) FileRestoreList(ctx context.Context, node, storage, volume, filepath string) ([]FileRestoreEntry, error) {
	if err := validateVolumeID(volume); err != nil {
		return nil, err
	}
	if filepath == "" {
		filepath = "/"
	}
	path, err := fileRestorePath(node, storage, "list", url.Values{"volume": {volume}, "filepath": {filepath}})
	if err != nil {
		return nil, err
	}
	var entries []FileRestoreEntry
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("list files in %s on %s: %w", volume, node, err)
	}
	return entries, nil
}
