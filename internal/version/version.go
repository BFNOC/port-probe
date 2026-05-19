package version

import "fmt"

var (
	Version   = "dev"
	GitCommit = "unknown"
	BuildTime = "unknown"
)

func String() string {
	return fmt.Sprintf("port-probe %s (commit: %s, built: %s)", Version, GitCommit, BuildTime)
}
