package traktor

// ! SetVolumes moves the folder Resolve looks for volumes in, for the length of a test.
func SetVolumes(dir string) func() {
	old := volumes
	volumes = dir
	return func() { volumes = old }
}
