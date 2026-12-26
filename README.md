# dump-operator

Kubernetes operator built with Kubebuilder v4 and **Go 1.26** (`dump.djkormo.github.io/v1alpha1`, `DumpSetup`) to attach ephemeral containers to running .NET and Java workloads (**Pod**, **Deployment**, or **StatefulSet**), execute debug tools installed in the target container, and upload dumps to **AWS S3**, **Rook-Ceph RGW**, or **SFTP**.

## Quick Start

1. **Generate deepcopy code & tidy modules** (requires Go 1.26+ & `controller-gen`):
   ```bash
   go get sigs.k8s.io/controller-runtime@latest k8s.io/api@latest k8s.io/apimachinery@latest k8s.io/client-go@latest
   go mod tidy
   controller-gen object paths="./api/..."
   ```

2. **Build the uploader image**:
   ```bash
   make docker-build-uploader UPLOADER_IMG=ghcr.io/djkormo/dump-uploader:latest
   ```

3. **Install CRD and RBAC**:
   ```bash
   make deploy
   ```

4. **Apply a sample `DumpSetup`**:
   ```bash
   kubectl apply -f config/samples/dump_v1alpha1_dumpsetup_deployment.yaml
   ```
