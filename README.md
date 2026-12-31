# kin-cd

Continuous Deployment for Kintone records in a Kubernetes environment.

> [!WARNING]
> Kintone is a trademark of Cybozu, Inc. This project is not affiliated or officially endorsed by Cybozu, Inc. or Kintone Corporation. Please do not send requests for additional features or bug fixes to account manager or customer support.


## Description

This project provides a controller for using Kintone as a source of truth for KinOps workflows in Kubernetes. Kintone app records are synchronized to Kubernetes custom resources based on the provided specifications. Currently, deleted records in a Kintone app cannot be synced.

## Getting Started

### Installation

`kin-cd` can be installed via Helm:

```sh
helm install --create-namespace --namespace kin-cd kin-cd oci://ghcr.io/hsn723/charts/kin-cd --version ${VERSION}
```

With `cluster: true`, `kin-cd` watches any namespace for `Application` resources and at this can potentially create any arbitrary custom resource in any namespace. To restrict which namespaces can deploy `Application` resources, specify them in `watchNamespaces`.

### Usage

Define a Custom Resource to which Kintone application records will be converted. To map the Kintone fields to the CR fields, [kinon](https://github.com/hsn723/kinon) is used, so the CR must contain the necessary struct tags and at the moment only such CRs are supported.

Example:

```go
type MyStructSpec struct {
    ID   int64  `kinon:"$id,type=__ID__" json:"id"`
    Name string `kinon:"名前,type=SINGLE_LINE_TEXT" json:"name"`
}
```

Create an `Application` resource to specify how to connect to your Kintone app and custom resource information.

```yaml
apiVersion: kin-cd.atelierhsn.com/v1
kind: Application
metadata:
  name: application-sample
spec:
  source:
    domain: example.cybozu.com
    app_id: 1
    record_pull_secret_ref:
      name: kintone-token
  target:
    target_resource:
      group: example.com
      version: v1
      kind: MyStruct
    target_resource_definition: github.com/example/foo@v1.0.0//api/v1

```

Type declarations for target custom resources can be preloaded by mounting the source files at `/opt/kin-cd/types`. Otherwise they are sourced from `proxy.golang.org` via `target_resource_definition`. Loading type declarations are necessary as the CRD leaves out struct tags, which `kin-cd` uses to convert Kintone records to CR. Loading type declarations from an external source should be done with care, whereas vendoring type declarations locally introduce the potential of specification skew as the vendored type declarations must be kept in sync with the in-cluster declarations. However, by vendoring type declarations it is also possible to "inject" kinon struct tags to them, allowing `kin-cd` to deploy to native Kubernetes resources such as `Secrets` or to CRs managed by another project such as `DNSEndpoints`.

The Secret referenced by `record_pull_secret_ref` must hold the API token under the `token` key:

```sh
kubectl create secret generic kintone-token --from-literal=token=${API_TOKEN}
```

The controller must also be granted access to your target resources through the Helm values:

```yaml
targetResources:
  - apiGroups: ["example.com"]
    resources: ["mystructs"]
```

Alternatively, create a `Role` and `RoleBinding` in each target namespace, granting `get`, `list`, `create`, `patch` and `delete` on the target resources to the controller's ServiceAccount (`kin-cd-controller` in the `kin-cd` namespace, if installed as above).

### Policies

In cluster mode, an `Application` can deploy arbitrary resources to arbitrary namespaces, which is not always desirable. This behavior can be restricted using `ApplicationPolicies`. If no `ApplicationPolicy` is defined, all resource deployments are permitted. If any `ApplicationPolicy` is defined, the resource deployment is permitted as long as one policy permits it. Deployments to the same target namespace as the source `Application` is always permitted as long as the controller has RBAC for the resource type.

An omitted `sourceNamespace` or `targetNamespace` matches all namespaces. `resources` must list every permitted resource type, and a rule without it permits nothing.

```yaml
apiVersion: kin-cd.atelierhsn.com/v1
kind: ApplicationPolicy
metadata:
  name: applicationpolicy-sample
spec:
  rules:
    - sourceNamespace:
        matchLabels:
          kubernetes.io/metadata.name: my-namespace
      targetNamespace:
        matchLabels:
          team: piyo
      resources:
        - group: apps
          version: v1
          kind: Deployment
```

At the moment, `ApplicationPolicies` are only read from the controller's namespace. Policies created elsewhere have no effect.

## Roadmap

- Add support for different ways to connect to Kintone (proxy, credentials)
- Add support inside Applications to provide type declarations
- Add metrics
- Add support for alternative go proxy servers and private modules

## License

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
