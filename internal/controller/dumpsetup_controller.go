package controller

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	dumpv1alpha1 "github.com/djkormo/dump-operator/api/v1alpha1"
)

// DumpSetupReconciler reconciles a DumpSetup object.
type DumpSetupReconciler struct {
	client.Client
	Clientset kubernetes.Interface
	Scheme    *runtime.Scheme
}

// +kubebuilder:rbac:groups=dump.djkormo.github.io,resources=dumpsetups,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=dump.djkormo.github.io,resources=dumpsetups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=dump.djkormo.github.io,resources=dumpsetups/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments;statefulsets,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods/ephemeralcontainers,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

func (r *DumpSetupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	var setup dumpv1alpha1.DumpSetup
	if err := r.Get(ctx, req.NamespacedName, &setup); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	triggerID := setup.Spec.TriggerID
	if triggerID == "" {
		triggerID = "default"
	}

	// If already completed for this triggerId, do nothing
	if setup.Status.LastTriggeredID == triggerID && (setup.Status.Phase == "Succeeded" || setup.Status.Phase == "Failed") {
		return ctrl.Result{}, nil
	}

	// If already running for this triggerId, poll status of all attached pods
	if setup.Status.LastTriggeredID == triggerID && setup.Status.Phase == "Running" {
		return r.pollPodStatuses(ctx, &setup)
	}

	// Resolve target pods from Pod, Deployment, or StatefulSet
	pods, err := r.resolveTargetPods(ctx, &setup)
	if err != nil {
		return r.setFailed(ctx, &setup, "TargetResolutionFailed", err.Error())
	}
	if len(pods) == 0 {
		return r.setFailed(ctx, &setup, "NoRunningPods", fmt.Sprintf("No running pods found for %s/%s", setup.Spec.Target.Kind, setup.Spec.Target.Name))
	}

	ts := time.Now().Unix()
	var podStatuses []dumpv1alpha1.PodDumpStatus

	for i, pod := range pods {
		ecName := fmt.Sprintf("dump-%s-%d-%d", setup.Spec.Runtime, ts, i)
		ec, err := r.buildEphemeralContainer(&setup, pod.Name, ecName)
		if err != nil {
			return r.setFailed(ctx, &setup, "InvalidSpec", err.Error())
		}

		podCopy := pod.DeepCopy()
		podCopy.Spec.EphemeralContainers = append(podCopy.Spec.EphemeralContainers, *ec)

		logger.Info("Attaching ephemeral container", "pod", pod.Name, "namespace", pod.Namespace, "ephemeralContainer", ecName)
		if _, err := r.Clientset.CoreV1().Pods(pod.Namespace).UpdateEphemeralContainers(
			ctx,
			pod.Name,
			podCopy,
			metav1.UpdateOptions{},
		); err != nil {
			return ctrl.Result{}, err
		}

		podStatuses = append(podStatuses, dumpv1alpha1.PodDumpStatus{
			PodName:                pod.Name,
			EphemeralContainerName: ecName,
			Phase:                  "Running",
		})
	}

	setup.Status.Phase = "Running"
	setup.Status.LastTriggeredID = triggerID
	setup.Status.PodStatuses = podStatuses
	meta.SetStatusCondition(&setup.Status.Conditions, metav1.Condition{
		Type:    "DumpReady",
		Status:  metav1.ConditionFalse,
		Reason:  "Running",
		Message: fmt.Sprintf("Attached ephemeral containers to %d pod(s)", len(podStatuses)),
	})

	if err := r.Status().Update(ctx, &setup); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
}

func (r *DumpSetupReconciler) resolveTargetPods(ctx context.Context, setup *dumpv1alpha1.DumpSetup) ([]corev1.Pod, error) {
	nn := types.NamespacedName{Namespace: setup.Namespace, Name: setup.Spec.Target.Name}

	switch setup.Spec.Target.Kind {
	case "Pod", "":
		var pod corev1.Pod
		if err := r.Get(ctx, nn, &pod); err != nil {
			return nil, err
		}
		if pod.Status.Phase != corev1.PodRunning {
			return nil, fmt.Errorf("pod %s is in phase %s, expected Running", pod.Name, pod.Status.Phase)
		}
		return []corev1.Pod{pod}, nil

	case "Deployment":
		var deploy appsv1.Deployment
		if err := r.Get(ctx, nn, &deploy); err != nil {
			return nil, err
		}
		return r.listRunningPodsBySelector(ctx, setup.Namespace, deploy.Spec.Selector, setup.Spec.Target.AllPods)

	case "StatefulSet":
		var sts appsv1.StatefulSet
		if err := r.Get(ctx, nn, &sts); err != nil {
			return nil, err
		}
		return r.listRunningPodsBySelector(ctx, setup.Namespace, sts.Spec.Selector, setup.Spec.Target.AllPods)

	default:
		return nil, fmt.Errorf("unsupported target kind: %s", setup.Spec.Target.Kind)
	}
}

func (r *DumpSetupReconciler) listRunningPodsBySelector(ctx context.Context, namespace string, labelSelector *metav1.LabelSelector, allPods bool) ([]corev1.Pod, error) {
	selector, err := metav1.LabelSelectorAsSelector(labelSelector)
	if err != nil {
		return nil, err
	}

	var podList corev1.PodList
	if err := r.List(ctx, &podList, client.InNamespace(namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return nil, err
	}

	var running []corev1.Pod
	for _, p := range podList.Items {
		if p.Status.Phase == corev1.PodRunning && p.DeletionTimestamp.IsZero() {
			running = append(running, p)
			if !allPods {
				break
			}
		}
	}
	return running, nil
}

func (r *DumpSetupReconciler) pollPodStatuses(ctx context.Context, setup *dumpv1alpha1.DumpSetup) (ctrl.Result, error) {
	allDone := true
	anyFailed := false

	for i := range setup.Status.PodStatuses {
		ps := &setup.Status.PodStatuses[i]
		if ps.Phase == "Succeeded" || ps.Phase == "Failed" {
			if ps.Phase == "Failed" {
				anyFailed = true
			}
			continue
		}

		var pod corev1.Pod
		if err := r.Get(ctx, types.NamespacedName{Namespace: setup.Namespace, Name: ps.PodName}, &pod); err != nil {
			if apierrors.IsNotFound(err) {
				ps.Phase = "Failed"
				ps.Message = "Pod deleted before dump completed"
				anyFailed = true
				continue
			}
			return ctrl.Result{}, err
		}

		foundTerminated := false
		for _, cs := range pod.Status.EphemeralContainerStatuses {
			if cs.Name != ps.EphemeralContainerName {
				continue
			}
			if cs.State.Terminated != nil {
				foundTerminated = true
				if cs.State.Terminated.ExitCode == 0 {
					ps.Phase = "Succeeded"
					ps.ArtifactURL = cs.State.Terminated.Message
					ps.Message = "Dump uploaded successfully"
				} else {
					ps.Phase = "Failed"
					ps.Message = fmt.Sprintf("Exit code %d: %s", cs.State.Terminated.ExitCode, cs.State.Terminated.Reason)
					anyFailed = true
				}
			}
			break
		}

		if !foundTerminated {
			allDone = false
		}
	}

	if allDone {
		if anyFailed {
			setup.Status.Phase = "Failed"
			meta.SetStatusCondition(&setup.Status.Conditions, metav1.Condition{
				Type:    "DumpReady",
				Status:  metav1.ConditionFalse,
				Reason:  "OneOrMoreFailed",
				Message: "One or more pod dumps failed; check status.podStatuses",
			})
		} else {
			setup.Status.Phase = "Succeeded"
			meta.SetStatusCondition(&setup.Status.Conditions, metav1.Condition{
				Type:    "DumpReady",
				Status:  metav1.ConditionTrue,
				Reason:  "Succeeded",
				Message: "All pod dumps captured and uploaded successfully",
			})
		}
		if err := r.Status().Update(ctx, setup); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	_ = r.Status().Update(ctx, setup)
	return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
}

func (r *DumpSetupReconciler) setFailed(ctx context.Context, setup *dumpv1alpha1.DumpSetup, reason, msg string) (ctrl.Result, error) {
	setup.Status.Phase = "Failed"
	meta.SetStatusCondition(&setup.Status.Conditions, metav1.Condition{
		Type:    "DumpReady",
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: msg,
	})
	_ = r.Status().Update(ctx, setup)
	return ctrl.Result{}, nil
}

func (r *DumpSetupReconciler) buildEphemeralContainer(setup *dumpv1alpha1.DumpSetup, podName, ecName string) (*corev1.EphemeralContainer, error) {
	env := []corev1.EnvVar{
		{Name: "RUNTIME", Value: setup.Spec.Runtime},
		{Name: "DUMP_TYPE", Value: setup.Spec.DumpType},
		{Name: "STORAGE_TYPE", Value: setup.Spec.Storage.Type},
		{Name: "POD_NAME", Value: podName},
		{Name: "POD_NAMESPACE", Value: setup.Namespace},
	}

	var secretName string
	switch setup.Spec.Storage.Type {
	case "s3", "rook-ceph":
		if setup.Spec.Storage.S3 == nil {
			return nil, fmt.Errorf("spec.storage.s3 is required for storage type %s", setup.Spec.Storage.Type)
		}
		s3 := setup.Spec.Storage.S3
		secretName = s3.CredentialsSecretRef
		env = append(env,
			corev1.EnvVar{Name: "S3_ENDPOINT", Value: s3.Endpoint},
			corev1.EnvVar{Name: "S3_BUCKET", Value: s3.Bucket},
			corev1.EnvVar{Name: "S3_REGION", Value: s3.Region},
			corev1.EnvVar{Name: "S3_PREFIX", Value: s3.Prefix},
		)
	case "sftp":
		if setup.Spec.Storage.SFTP == nil {
			return nil, fmt.Errorf("spec.storage.sftp is required for storage type sftp")
		}
		sftp := setup.Spec.Storage.SFTP
		secretName = sftp.CredentialsSecretRef
		port := sftp.Port
		if port == 0 {
			port = 22
		}
		env = append(env,
			corev1.EnvVar{Name: "SFTP_HOST", Value: sftp.Host},
			corev1.EnvVar{Name: "SFTP_PORT", Value: fmt.Sprintf("%d", port)},
			corev1.EnvVar{Name: "SFTP_PATH", Value: sftp.Path},
		)
	default:
		return nil, fmt.Errorf("unsupported storage type: %s", setup.Spec.Storage.Type)
	}

	ec := &corev1.EphemeralContainer{
		EphemeralContainerCommon: corev1.EphemeralContainerCommon{
			Name:            ecName,
			Image:           setup.Spec.DebugImage,
			ImagePullPolicy: corev1.PullIfNotPresent,
			Env:             env,
			EnvFrom: []corev1.EnvFromSource{
				{
					SecretRef: &corev1.SecretEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
					},
				},
			},
			SecurityContext: &corev1.SecurityContext{
				Capabilities: &corev1.Capabilities{
					Add: []corev1.Capability{"SYS_PTRACE"},
				},
			},
		},
		TargetContainerName: setup.Spec.Target.TargetContainerName,
	}
	return ec, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *DumpSetupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&dumpv1alpha1.DumpSetup{}).
		Complete(r)
}
