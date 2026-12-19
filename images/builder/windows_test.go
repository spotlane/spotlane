package builder

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func readImageFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func inOrder(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		i := strings.Index(s, p)
		if i < 0 {
			t.Fatalf("%q missing or out of order", p)
		}
		s = s[i+len(p):]
	}
}

func TestWindowsAWSImageSkipsSysprepByDefault(t *testing.T) {
	hcl := readImageFile(t, "packer/windows.pkr.hcl")
	if !regexp.MustCompile(`variable "aws_windows_generalize" \{\s+type\s+= bool\s+default\s+= false\n`).MatchString(hcl) {
		t.Error("aws_windows_generalize must default to false")
	}
	last := hcl[strings.LastIndex(hcl, `provisioner "powershell"`):]
	inOrder(t, last, `SPOTLANE_GENERALIZE = "${var.aws_windows_generalize}"`, "99-generalize.ps1")

	script := readImageFile(t, "scripts/windows/99-generalize.ps1")
	inOrder(t, script,
		"'aws' {",
		"if ($env:SPOTLANE_GENERALIZE -ne 'true') {",
		"-Arguments 'reset', '--clean'",
		`state\.run-once') { throw`,
		"exit 0",
		"-Arguments 'sysprep', '--clean'",
		"'gcp' {",
		"GCESysprep",
		"'azure' {",
		"'/generalize'",
		"IMAGE_STATE_GENERALIZE_RESEAL_TO_OOBE",
	)
}

func TestWindowsAWSImageRandomizesAdministratorPassword(t *testing.T) {
	script := readImageFile(t, "scripts/windows/60-cloud.ps1")
	inOrder(t, script, "task: setAdminAccount", "type: random")
	if strings.Contains(script, "doNothing") {
		t.Error("VMs of an image without sysprep would share the build VM's Administrator password")
	}
}

func TestWindowsServicingEndsBeforeLastRestart(t *testing.T) {
	hcl := readImageFile(t, "packer/windows.pkr.hcl")
	last := strings.LastIndex(hcl, `provisioner "windows-restart"`)
	servicing := strings.Index(hcl, "80-servicing.ps1")
	if servicing < 0 || servicing > last {
		t.Error("component cleanup must run before the last restart, or every VM finishes it on first boot")
	}
	for _, name := range []string{"90-cleanup.ps1", "99-generalize.ps1"} {
		if strings.Contains(readImageFile(t, "scripts/windows/"+name), "Dism.exe") {
			t.Errorf("%s runs servicing after the last restart", name)
		}
	}
}

func TestWindowsGCPImageDeletesBuildAccountOnFirstBoot(t *testing.T) {
	script := readImageFile(t, "scripts/windows/99-generalize.ps1")
	start, end := strings.Index(script, "'gcp' {"), strings.Index(script, "'azure' {")
	if start < 0 || end < start {
		t.Fatal("no gcp section before the azure section")
	}
	inOrder(t, script[start:end],
		"GCESysprep -NoShutdown",
		"$user = $env:USERNAME",
		`SetupComplete.cmd"`,
		`instance_setup\.ps1') { throw`,
		"net user `\"$user`\" /delete",
		"$firstBoot\")",
	)
}

func TestWindowsBuildHoldsProfileFromFirstUploadToLastStep(t *testing.T) {
	hcl := readImageFile(t, "packer/windows.pkr.hcl")
	start := strings.Index(hcl, "build {")
	if start < 0 {
		t.Fatal("no build block")
	}
	inOrder(t, hcl[start:],
		"hold-profile.ps1",
		`provisioner "file"`,
		"source      = var.spotlane_binary",
		`provisioner "windows-restart"`,
		"99-generalize.ps1",
	)

	hold := readImageFile(t, "scripts/windows/hold-profile.ps1")
	inOrder(t, hold, "$name = 'Spotlane build profile'", "-AtStartup", "-LogonType S4U", "Start-ScheduledTask")
	inOrder(t, readImageFile(t, "scripts/windows/99-generalize.ps1"),
		"Unregister-ScheduledTask -TaskName 'Spotlane build profile'",
		"switch ($env:SPOTLANE_CLOUD)",
	)
}
