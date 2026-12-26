package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DumpSetupSpec defines the desired state of DumpSetup.
type DumpSetupSpec struct {
	// Target specifies the Pod, Deployment, or StatefulSet to attach ephemeral containers to.
	Target TargetSpec `json:"target"`

	// Runtime specifies whether the target is "dotnet" or "java".
	// +kubebuilder:validation:Enum=dotnet;java
	Runtime string `json:"runtime"`

	// DumpType specifies the artifact to collect.
	// +kubebuilder:validation:Enum=heap;thread;gcdump;jfr;full
	DumpType string `json:"dumpType"`

	// DebugImage is the container image containing the uploader script (e.g., ghcr.io/djkormo/dump-uploader:latest).
	DebugImage string `json:"debugImage"`

	// Storage defines where the resulting dump file should be uploaded.
	Storage StorageSpec `json:"storage"`

	// TriggerID allows re-triggering a dump by changing this value.
	// +optional
	TriggerID string `json:"triggerId,omitempty"`
}

// TargetSpec identifies the target workload (Pod, Deployment, or StatefulSet) and container.
type TargetSpec struct {
	// Kind specifies the workload kind: Pod, Deployment, or StatefulSet.
	// +kubebuilder:validation:Enum=Pod;Deployment;StatefulSet
	// +kubebuilder:default=Pod
	Kind string `json:"kind"`

	// Name specifies the name of the Pod, Deployment, or StatefulSet in the same namespace.
	Name string `json:"name"`

	// TargetContainerName is the name of the container inside the pod to share process namespace with.
	TargetContainerName string `json:"targetContainerName"`

	// AllPods when true attaches the ephemeral container to every Running pod of a Deployment/StatefulSet.
	// When false (default), only the first Running pod is dumped.
	// +optional
	AllPods bool `json:"allPods,omitempty"`
}

// StorageSpec configures the external storage destination.
type StorageSpec struct {
	// Type specifies the external storage backend.
	// +kubebuilder:validation:Enum=s3;sftp;rook-ceph
	Type string `json:"type"`

	// S3 configuration (used for both "s3" and "rook-ceph" RGW endpoints).
	// +optional
	S3 *S3StorageSpec `json:"s3,omitempty"`

	// SFTP configuration.
	// +optional
	SFTP *SFTPStorageSpec `json:"sftp,omitempty"`
}

// S3StorageSpec defines S3 / Rook-Ceph RGW upload parameters.
type S3StorageSpec struct {
	// Endpoint URL (required for Rook-Ceph RGW or MinIO, e.g., https://rgw.external.local).
	// +optional
	Endpoint string `json:"endpoint,omitempty"`
	Bucket   string `json:"bucket"`
	// +optional
	Region string `json:"region,omitempty"`
	// +optional
	Prefix string `json:"prefix,omitempty"`
	// CredentialsSecretRef must contain keys: AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY.
	CredentialsSecretRef string `json:"credentialsSecretRef"`
}

// SFTPStorageSpec defines SFTP upload parameters.
type SFTPStorageSpec struct {
	Host string `json:"host"`
	// +optional
	// +kubebuilder:default=22
	Port int32  `json:"port,omitempty"`
	Path string `json:"path"`
	// CredentialsSecretRef must contain: SFTP_USER and either SFTP_PASSWORD or SSH_PRIVATE_KEY.
	CredentialsSecretRef string `json:"credentialsSecretRef"`
}

// PodDumpStatus tracks the dump execution on an individual pod.
type PodDumpStatus struct {
	PodName                string `json:"podName"`
	EphemeralContainerName string `json:"ephemeralContainerName,omitempty"`
	Phase                  string `json:"phase,omitempty"`
	ArtifactURL            string `json:"artifactUrl,omitempty"`
	Message                string `json:"message,omitempty"`
}

// DumpSetupStatus defines the observed state of DumpSetup.
type DumpSetupStatus struct {
	// Phase: Pending, Running, Succeeded, Failed.
	// +optional
	Phase string `json:"phase,omitempty"`
	// LastTriggeredID tracks the last processed spec.triggerId.
	// +optional
	LastTriggeredID string `json:"lastTriggeredId,omitempty"`
	// PodStatuses tracks per-pod execution details.
	// +optional
	PodStatuses []PodDumpStatus `json:"podStatuses,omitempty"`
	// Conditions provide standard Kubernetes status conditions.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="TargetKind",type=string,JSONPath=`.spec.target.kind`
// +kubebuilder:printcolumn:name="TargetName",type=string,JSONPath=`.spec.target.name`
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.spec.runtime`
// +kubebuilder:printcolumn:name="Storage",type=string,JSONPath=`.spec.storage.type`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// DumpSetup is the Schema for the dumpsetups API.
type DumpSetup struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   DumpSetupSpec   `json:"spec,omitempty"`
	Status DumpSetupStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// DumpSetupList contains a list of DumpSetup.
type DumpSetupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []DumpSetup `json:"items"`
}

func init() {
	SchemeBuilder.Register(&DumpSetup{}, &DumpSetupList{})
}
