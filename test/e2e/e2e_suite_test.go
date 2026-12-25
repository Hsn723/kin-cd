//go:build e2e
// +build e2e

/*
Copyright 2026 Hsn723.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package e2e

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hsn723/kin-cd/test/utils"
)

var (
	controllerImage = "example.com/kin-cd:v0.0.1"
	mockImage       = "example.com/kintone-mock:v0.0.1"
)

func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	SetDefaultEventuallyTimeout(2 * time.Minute)
	SetDefaultEventuallyPollingInterval(time.Second)
	_, _ = fmt.Fprintf(GinkgoWriter, "Starting kin-cd e2e test suite\n")
	RunSpecs(t, "e2e suite")
}

func run(name string, args ...string) string {
	out, err := utils.Run(exec.Command(name, args...))
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return out
}

var _ = BeforeSuite(func() {
	By("building the controller image")
	run("make", "build", "docker-build", "GOOS=linux", "IMG="+controllerImage)

	By("building the mock server image")
	dir := GinkgoT().TempDir()
	run("env", "CGO_ENABLED=0", "GOOS=linux", "go", "build",
		"-o", filepath.Join(dir, "mockserver"), "./test/e2e/mockserver")
	run("docker", "build", "-t", mockImage, "-f", "test/e2e/mockserver/Dockerfile", dir)

	By("loading the images into kind")
	Expect(utils.LoadImageToKindClusterWithName(controllerImage)).To(Succeed())
	Expect(utils.LoadImageToKindClusterWithName(mockImage)).To(Succeed())

})

var _ = AfterSuite(func() {
})
