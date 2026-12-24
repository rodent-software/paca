package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"rodent.software/paca/artifact"
	"rodent.software/paca/pacafile"
)

func printBuildPlan(w io.Writer, plan pacafile.Plan, baseDigest string) error {
	definition := plan.File
	fmt.Fprintf(w, "name       %s\n", definition.Name)
	fmt.Fprintf(w, "platform   %s/%s\n", plan.Platform.OS, plan.Platform.Arch)
	fmt.Fprintf(w, "boot       %s\n", plan.Platform.Boot)
	fmt.Fprintf(w, "bootstrap  %s\n", describeBootstrap(definition))
	if baseDigest != "" {
		fmt.Fprintf(w, "base       scratch (%s)\n", baseDigest)
	} else {
		fmt.Fprintln(w, "base       scratch")
	}
	if definition.Image.Policy != "" {
		data, source, err := pacafile.ResolvePolicy(definition)
		if err != nil {
			return err
		}
		if isPolicyPreset(source) {
			fmt.Fprintf(w, "policy     %s (%s)\n", source, artifactDigest(data))
		} else {
			fmt.Fprintf(w, "policy     %s (%s)\n", absolutePlanPath(definition.ResolvePolicyPath(source)), artifactDigest(data))
		}
	}
	fmt.Fprintf(w, "context    %s\n", absolutePlanPath(definition.ContextDir()))
	fmt.Fprintf(w, "backend    %s\n", plan.Backend)
	fmt.Fprintf(w, "shell      %s\n", definition.Build.Shell)
	if definition.Build.Workdir != "" {
		fmt.Fprintf(w, "workdir    %s\n", definition.Build.Workdir)
	}
	if definition.Build.User != "" {
		fmt.Fprintf(w, "user       %s\n", definition.Build.User)
	}
	fmt.Fprintf(w, "network    %s\n", effectiveNetwork(plan.Platform, definition.Build.Network))
	fmt.Fprintf(w, "cpu        %s\n", effectiveCPU(plan.Platform, definition.Resources.CPU))
	fmt.Fprintf(w, "memory     %s\n", effectiveMemory(plan.Platform, definition.Resources.Memory))
	fmt.Fprintf(w, "steps      %d\n", len(definition.Build.Steps))
	for index, step := range definition.Build.Steps {
		action, summary := describePlanStep(definition, step)
		modifiers := make([]string, 0, 3)
		if step.Cache {
			modifiers = append(modifiers, "cache")
		}
		if len(step.Secrets) > 0 {
			modifiers = append(modifiers, "secrets="+strings.Join(step.Secrets, ","))
		}
		if len(step.Caches) > 0 {
			modifiers = append(modifiers, "caches="+strings.Join(step.Caches, ","))
		}
		suffix := ""
		if len(modifiers) > 0 {
			suffix = "  [" + strings.Join(modifiers, " ") + "]"
		}
		fmt.Fprintf(w, "  %2d. %-6s %s%s\n", index+1, action, summary, suffix)
	}
	for _, secret := range definition.Build.Secrets {
		fmt.Fprintf(w, "secret     %s -> %s\n", secret.ID, secret.Target)
	}
	for _, cache := range definition.Build.Caches {
		fmt.Fprintf(w, "cache      %s -> %s\n", cache.ID, cache.Target)
	}
	for _, warning := range planWarnings(plan) {
		fmt.Fprintf(w, "warning    %s\n", warning)
	}
	fmt.Fprintf(w, "target     %s\n", plan.Target)
	return nil
}

func describeBootstrap(definition pacafile.File) string {
	if definition.Bootstrap == nil {
		return "(missing)"
	}
	sourceText := func(source pacafile.Source) string {
		if strings.TrimSpace(source.Catalog) != "" && strings.TrimSpace(source.URL) == "" {
			return source.Catalog
		}
		url := source.URL
		if url == "" {
			url = source.Catalog
		}
		if strings.TrimSpace(source.SHA256) != "" {
			return url + " (sha256:" + strings.TrimPrefix(strings.TrimSpace(source.SHA256), "sha256:") + ")"
		}
		return url
	}
	switch {
	case definition.Bootstrap.Linux != nil:
		return "linux rootfs " + sourceText(definition.Bootstrap.Linux.Rootfs)
	case definition.Bootstrap.MacOS != nil:
		text := "macos restoreImage " + sourceText(definition.Bootstrap.MacOS.RestoreImage)
		if definition.Bootstrap.MacOS.DiskSize != "" {
			text += " (disk " + definition.Bootstrap.MacOS.DiskSize + ")"
		}
		return text
	case definition.Bootstrap.Windows != nil:
		boot := definition.Bootstrap.Windows
		text := "windows iso " + sourceText(boot.ISO)
		if boot.DiskSize != "" {
			text += " (disk " + boot.DiskSize
			if boot.ImageIndex > 0 {
				text += fmt.Sprintf(", index %d", boot.ImageIndex)
			}
			text += ")"
		} else if boot.ImageIndex > 0 {
			text += fmt.Sprintf(" (index %d)", boot.ImageIndex)
		}
		return text
	default:
		return "(missing)"
	}
}

func isPolicyPreset(source string) bool {
	return source == "closed" || source == "open"
}

func artifactDigest(data []byte) string {
	return artifact.FromBytes(data).String()
}

func absolutePlanPath(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

func describePlanStep(file pacafile.File, step pacafile.Step) (string, string) {
	switch {
	case step.Run != nil:
		return "run", summarizePlanText(*step.Run, 100)
	case step.Copy != nil:
		source := file.ResolveCopySource(step.Copy.From)
		summary := fmt.Sprintf("%s -> %s", absolutePlanPath(source), step.Copy.To)
		if step.Copy.Mode != "" {
			summary += " (mode " + step.Copy.Mode + ")"
		}
		if step.Copy.Owner != "" {
			summary += " (owner " + step.Copy.Owner + ")"
		}
		return "copy", summary
	case step.Reboot != nil:
		if step.Reboot.Timeout != "" {
			return "reboot", "timeout " + step.Reboot.Timeout
		}
		return "reboot", ""
	default:
		return "step", ""
	}
}

func summarizePlanText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	if limit > 0 && len(value) > limit {
		return value[:limit-3] + "..."
	}
	return value
}

func planWarnings(plan pacafile.Plan) []string {
	var warnings []string
	definition := plan.File
	for index, step := range definition.Build.Steps {
		if step.Cache && (len(step.Secrets) > 0 || len(step.Caches) > 0) {
			warnings = append(warnings, fmt.Sprintf("step %d will not be cached because it references secrets or cache mounts", index+1))
		}
	}
	if plan.Platform.OS == "windows" && definition.Build.VTPM {
		warnings = append(warnings, "build.vtpm disables step caching for Windows builds")
	}
	if plan.HostOS == "windows" && plan.Platform.OS == "linux" && effectiveNetwork(plan.Platform, definition.Build.Network) != "none" {
		warnings = append(warnings, "Linux guests on Windows require build.network: none")
	}
	return warnings
}
