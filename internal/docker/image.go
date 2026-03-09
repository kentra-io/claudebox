package docker

import (
	"fmt"
)

// EnsureImage checks that the Docker image exists locally.
func EnsureImage(cmd Commander, imageName string) error {
	_, _, exitCode, _ := cmd.Run("docker", "image", "inspect", imageName)
	if exitCode == 0 {
		return nil
	}
	return fmt.Errorf("image %q not found locally. Run 'cb build' first", imageName)
}

// BuildImage builds a Docker image from a Dockerfile.
func BuildImage(cmd Commander, contextDir, dockerfile, tag string) error {
	fmt.Printf("Building %s ...\n", tag)
	return runDocker(cmd, "build", "-t", tag, "-f", dockerfile, contextDir)
}
