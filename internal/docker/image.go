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

// BuildImage builds a Docker image from a Dockerfile. Extra flags (e.g.
// --build-arg KEY=VAL) can be passed via extraArgs; they are inserted before
// the context directory.
func BuildImage(cmd Commander, contextDir, dockerfile, tag string, extraArgs ...string) error {
	fmt.Printf("Building %s ...\n", tag)
	args := []string{"build", "-t", tag, "-f", dockerfile}
	args = append(args, extraArgs...)
	args = append(args, contextDir)
	return runDocker(cmd, args...)
}
