package updater

import "context"

// LatestGeodataReleaseAPI is the GitHub API endpoint for Loyalsoldier/v2ray-rules-dat releases.
const LatestGeodataReleaseAPI = "https://api.github.com/repos/Loyalsoldier/v2ray-rules-dat/releases/latest"

// LatestGeodataReleasePageURL is the GitHub Releases redirect endpoint for Loyalsoldier/v2ray-rules-dat.
const LatestGeodataReleasePageURL = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest"

// CheckLatestGeodata fetches the latest release tag for Loyalsoldier/v2ray-rules-dat,
// preferring the zero-quota github.com releases/latest redirect and falling back to the GitHub API.
func CheckLatestGeodata(ctx context.Context, opts HTTPClientOptions) (*Release, error) {
	if rel, err := CheckLatestReleaseByRedirect(ctx, LatestGeodataReleasePageURL, opts); err == nil {
		return rel, nil
	}
	return CheckLatestFromURL(ctx, LatestGeodataReleaseAPI, opts)
}
