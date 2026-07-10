package version

var Version = "dev"

func Valid(v string) bool {
	return v != ""
}
