package deployer

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

type Deployer struct {
	repoURL      string
	deployUser   string
	goBinaryPath string
	workDir      string

	mu        sync.Mutex
	deploying bool
}

func NewDeployer(repoURL, deployUser, goBinaryPath, workDir string) *Deployer {
	return &Deployer{
		repoURL:      repoURL,
		deployUser:   deployUser,
		goBinaryPath: goBinaryPath,
		workDir:      workDir,
	}
}

// IsDeploying returns whether a deployment is currently in progress.
func (d *Deployer) IsDeploying() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deploying
}

// Deploy clones the ARO-HCP repo and runs the personal-dev-env make target.
// It runs in the caller's goroutine; use go d.Deploy(...) to run in background.
func (d *Deployer) Deploy(ctx context.Context, progressFn func(line string)) error {
	d.mu.Lock()
	if d.deploying {
		d.mu.Unlock()
		return fmt.Errorf("deployment already in progress")
	}
	d.deploying = true
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		d.deploying = false
		d.mu.Unlock()
	}()

	repoDir := filepath.Join(d.workDir, "ARO-HCP")

	// Always start fresh: remove any existing repo and clone again
	if err := os.RemoveAll(repoDir); err != nil {
		return fmt.Errorf("failed to clean up previous repo dir: %w", err)
	}
	log.Printf("Shallow cloning %s into %s", d.repoURL, repoDir)
	if err := d.runCommand(ctx, d.workDir, progressFn, "git", "clone", "--depth", "1", d.repoURL, "ARO-HCP"); err != nil {
		return fmt.Errorf("failed to clone repo: %w", err)
	}
	defer func() {
		log.Printf("Removing cloned repo at %s", repoDir)
		if err := os.RemoveAll(repoDir); err != nil {
			log.Printf("Failed to remove repo dir: %v", err)
		}
	}()

	// Run make personal-dev-env
	deployEnvVars := []string{
		fmt.Sprintf("USER=%s", d.deployUser),
		"PERSIST=true",
		"GITHUB_ACTIONS=true",
		fmt.Sprintf("GO=%s", d.goBinaryPath),
	}
	log.Printf("Executing create command: %s make personal-dev-env (dir: %s)", strings.Join(deployEnvVars, " "), repoDir)
	cmd := exec.CommandContext(ctx, "make", "personal-dev-env")
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), deployEnvVars...)

	if err := d.streamCommand(cmd, progressFn); err != nil {
		return fmt.Errorf("make personal-dev-env failed: %w", err)
	}

	log.Printf("Cluster creation completed successfully")
	return nil
}

// Cleanup clones the repo, runs the cleanup-entrypoint make target, then removes the repo.
func (d *Deployer) Cleanup(ctx context.Context, progressFn func(line string)) error {
	repoDir := filepath.Join(d.workDir, "ARO-HCP")

	// Clone fresh copy for cleanup
	if err := os.RemoveAll(repoDir); err != nil {
		return fmt.Errorf("failed to clean up previous repo dir: %w", err)
	}
	log.Printf("Shallow cloning %s into %s for cleanup", d.repoURL, repoDir)
	if err := d.runCommand(ctx, d.workDir, progressFn, "git", "clone", "--depth", "1", d.repoURL, "ARO-HCP"); err != nil {
		return fmt.Errorf("failed to clone repo for cleanup: %w", err)
	}
	defer func() {
		log.Printf("Removing cloned repo at %s", repoDir)
		if err := os.RemoveAll(repoDir); err != nil {
			log.Printf("Failed to remove repo dir: %v", err)
		}
	}()

	log.Printf("Executing cleanup command: USER=%s make cleanup-entrypoint/Region CLEANUP_DRY_RUN=false CLEANUP_WAIT=true (dir: %s)", d.deployUser, repoDir)
	cmd := exec.CommandContext(ctx, "make", "cleanup-entrypoint/Region", "CLEANUP_DRY_RUN=false", "CLEANUP_WAIT=true")
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), fmt.Sprintf("USER=%s", d.deployUser))

	if err := d.streamCommand(cmd, progressFn); err != nil {
		return fmt.Errorf("make cleanup-entrypoint/Region failed: %w", err)
	}

	log.Printf("Cleanup completed successfully")
	return nil
}

func (d *Deployer) runCommand(ctx context.Context, dir string, progressFn func(line string), name string, args ...string) error {
	log.Printf("Executing command: %s %s (dir: %s)", name, strings.Join(args, " "), dir)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	return d.streamCommand(cmd, progressFn)
}

func (d *Deployer) streamCommand(cmd *exec.Cmd, progressFn func(line string)) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start command: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		log.Printf("[deploy] %s", line)
		if progressFn != nil {
			progressFn(line)
		}
	}

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("command failed: %w", err)
	}
	return nil
}
