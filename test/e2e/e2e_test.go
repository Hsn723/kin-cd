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
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hsn723/kin-cd/test/utils"
)

const (
	controllerNamespace = "kin-cd"
	appNamespace        = "kin-cd-e2e"
	widgetNamespace     = "kin-cd-e2e-widgets"
	testdata            = "test/e2e/testdata"
	serviceAccountName  = "controller"
	metricsServiceName  = "kin-cd-controller-metrics"
)

func applyConfigMap(namespace, name, fromFile string) {
	manifest := run("kubectl", "create", "configmap", name, "-n", namespace,
		"--from-file="+fromFile, "--dry-run=client", "-o", "yaml")
	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(manifest)
	_, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
}

func widgetField(g Gomega, name, jsonPath string) string {
	out, err := utils.Run(exec.Command("kubectl", "get", "widgets.test.atelierhsn.com", name,
		"-n", widgetNamespace, "-o", "jsonpath="+jsonPath))
	g.Expect(err).NotTo(HaveOccurred())
	return out
}

func expectNoWidget(g Gomega, name string) {
	out, err := utils.Run(exec.Command("kubectl", "get", "widgets.test.atelierhsn.com", name,
		"-n", widgetNamespace, "--ignore-not-found", "-o", "name"))
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(out).To(BeEmpty())
}

func dump(title string, args ...string) {
	out, err := utils.Run(exec.Command("kubectl", args...))
	if err != nil {
		GinkgoWriter.Printf("Failed to get %s: %s\n", title, err)
		return
	}
	GinkgoWriter.Printf("%s:\n%s\n", title, out)
}

var _ = Describe("kin-cd", Ordered, func() {
	var controllerPodName string

	BeforeAll(func() {
		By("creating namespaces and the target CRD")
		run("kubectl", "apply", "-f", testdata+"/manifests/setup.yaml")
		run("kubectl", "wait", "--for=condition=Established", "crd/widgets.test.atelierhsn.com")

		By("creating a certificate for the mock server")
		dir := GinkgoT().TempDir()
		crt, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
		run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
			"-subj", "/CN=kintone-mock",
			"-addext", "subjectAltName=DNS:kintone-mock."+appNamespace+".svc",
			"-keyout", key, "-out", crt)
		run("kubectl", "create", "secret", "tls", "kintone-mock-tls", "-n", appNamespace, "--cert="+crt, "--key="+key)
		applyConfigMap(controllerNamespace, "kintone-mock-ca", crt)

		By("deploying the mock server")
		run("kubectl", "create", "secret", "generic", "kintone-token", "-n", appNamespace, "--from-literal=token=e2e-token")
		applyConfigMap(appNamespace, "records", testdata+"/records/approved")
		run("kubectl", "apply", "-f", testdata+"/manifests/mock.yaml")
		run("kubectl", "rollout", "status", "deployment/kintone-mock", "-n", appNamespace, "--timeout=2m")

		By("installing kin-cd")
		applyConfigMap(controllerNamespace, "type-declarations", testdata+"/types")
		run("helm", "install", "kin-cd", "charts/kin-cd", "-n", controllerNamespace,
			"-f", testdata+"/values.yaml", "--wait", "--timeout=2m")
	})

	AfterAll(func() {
		By("cleaning up the curl pod for metrics")
		_, _ = utils.Run(exec.Command("kubectl", "delete", "pod", "curl-metrics", "-n", controllerNamespace))
	})

	AfterEach(func() {
		if !CurrentSpecReport().Failed() {
			return
		}
		dump("Controller logs", "logs", controllerPodName, "-n", controllerNamespace)
		dump("Controller events", "get", "events", "-n", controllerNamespace, "--sort-by=.lastTimestamp")
		dump("Application events", "get", "events", "-n", appNamespace, "--sort-by=.lastTimestamp")
		dump("Metrics logs", "logs", "curl-metrics", "-n", controllerNamespace)
		dump("Controller pod description", "describe", "pod", controllerPodName, "-n", controllerNamespace)
	})

	It("should run successfully", func() {
		Eventually(func(g Gomega) {
			out, err := utils.Run(exec.Command("kubectl", "get", "pods", "-n", controllerNamespace,
				"-l", "app.kubernetes.io/name=kin-cd",
				"-o", `go-template={{ range .items }}{{ if not .metadata.deletionTimestamp }}{{ .metadata.name }}{{ "\n" }}{{ end }}{{ end }}`))
			g.Expect(err).NotTo(HaveOccurred())
			podNames := utils.GetNonEmptyLines(out)
			g.Expect(podNames).To(HaveLen(1), "expected 1 controller pod running")
			controllerPodName = podNames[0]

			phase, err := utils.Run(exec.Command("kubectl", "get", "pod", controllerPodName,
				"-n", controllerNamespace, "-o", "jsonpath={.status.phase}"))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(phase).To(Equal("Running"))
		}).Should(Succeed())
	})

	It("should create resources from records", func() {
		run("kubectl", "apply", "-f", testdata+"/manifests/application.yaml")

		Eventually(func(g Gomega) {
			g.Expect(widgetField(g, "widgets-1", "{.spec.record_id} {.spec.name} {.spec.count}")).To(Equal("1 foo 3"))
			g.Expect(widgetField(g, "widgets-2", "{.spec.name}")).To(Equal("bar"))
		}).Should(Succeed())
		run("kubectl", "wait", "--for=condition=Synced", "application/widgets", "-n", appNamespace, "--timeout=1m")
	})

	It("should ensure the metrics endpoint is serving metrics", func() {
		By("validating that the metrics service is available")
		run("kubectl", "get", "service", metricsServiceName, "-n", controllerNamespace)

		By("verifying that the controller is serving the metrics server")
		Eventually(func(g Gomega) {
			out, err := utils.Run(exec.Command("kubectl", "logs", controllerPodName, "-n", controllerNamespace))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(out).To(ContainSubstring("Serving metrics server"))
		}).Should(Succeed())

		By("creating the curl-metrics pod to access the metrics endpoint")
		script := fmt.Sprintf("for i in $(seq 1 30); do curl -v -f http://%s.%s.svc:8080/metrics && exit 0 || sleep 2; done; exit 1",
			metricsServiceName, controllerNamespace)
		overrides := fmt.Sprintf(`{
			"spec": {
				"containers": [{
					"name": "curl",
					"image": "curlimages/curl:8.11.1",
					"command": ["/bin/sh", "-c"],
					"args": [%q],
					"securityContext": {
						"readOnlyRootFilesystem": true,
						"allowPrivilegeEscalation": false,
						"capabilities": {"drop": ["ALL"]},
						"runAsNonRoot": true,
						"runAsUser": 1000,
						"seccompProfile": {"type": "RuntimeDefault"}
					}
				}]
			}
		}`, script)
		run("kubectl", "run", "curl-metrics", "-n", controllerNamespace, "--restart=Never",
			"--image=curlimages/curl:8.11.1", "--overrides="+overrides)
		run("kubectl", "wait", "--for=jsonpath={.status.phase}=Succeeded", "pod/curl-metrics",
			"-n", controllerNamespace, "--timeout=5m")

		By("getting the metrics by checking curl-metrics logs")
		metricsOutput, err := getMetricsOutput()
		Expect(err).NotTo(HaveOccurred())
		Expect(metricsOutput).To(ContainSubstring("< HTTP/1.1 200 OK"))
		Expect(metricsOutput).To(ContainSubstring(`controller_runtime_reconcile_total{controller="application"`))
	})

	It("should update and delete resources when records change", func() {
		applyConfigMap(appNamespace, "records", testdata+"/records/retired")

		// mounted ConfigMaps can take over a minute to refresh
		Eventually(func(g Gomega) {
			g.Expect(widgetField(g, "widgets-1", "{.spec.name}")).To(Equal("foo-updated"))
			expectNoWidget(g, "widgets-2")
		}).WithTimeout(3 * time.Minute).Should(Succeed())
	})

	It("should clean up cross-namespace resources with the Application", func() {
		run("kubectl", "delete", "application", "widgets", "-n", appNamespace, "--timeout=1m")

		Eventually(func(g Gomega) {
			expectNoWidget(g, "widgets-1")
		}).Should(Succeed())
	})
})

func serviceAccountToken() (string, error) {
	const tokenRequestRawString = `{
		"apiVersion": "authentication.k8s.io/v1",
		"kind": "TokenRequest"
	}`

	By("creating temporary file to store the token request")
	secretName := fmt.Sprintf("%s-token-request", serviceAccountName)
	tokenRequestFile := filepath.Join("/tmp", secretName)
	err := os.WriteFile(tokenRequestFile, []byte(tokenRequestRawString), os.FileMode(0o644))
	if err != nil {
		return "", err
	}

	var out string
	verifyTokenCreation := func(g Gomega) {
		By("executing kubectl command to create the token")
		cmd := exec.Command("kubectl", "create", "--raw", fmt.Sprintf(
			"/api/v1/namespaces/%s/serviceaccounts/%s/token",
			controllerNamespace,
			serviceAccountName,
		), "-f", tokenRequestFile)

		output, err := cmd.CombinedOutput()
		g.Expect(err).NotTo(HaveOccurred())

		By("parsing the JSON output to extract the token")
		var token tokenRequest
		err = json.Unmarshal(output, &token)
		g.Expect(err).NotTo(HaveOccurred())

		out = token.Status.Token
	}
	Eventually(verifyTokenCreation).Should(Succeed())

	return out, err
}

func getMetricsOutput() (string, error) {
	By("getting the curl-metrics logs")
	cmd := exec.Command("kubectl", "logs", "curl-metrics", "-n", controllerNamespace)
	return utils.Run(cmd)
}

type tokenRequest struct {
	Status struct {
		Token string `json:"token"`
	} `json:"status"`
}
