package docker

// EnsureNetwork creates the Docker network if it doesn't exist.
func EnsureNetwork(cmd Commander, name string) error {
	_, _, exitCode, _ := cmd.Run("docker", "network", "inspect", name)
	if exitCode == 0 {
		return nil // already exists
	}

	return runDocker(cmd, "network", "create", name)
}
