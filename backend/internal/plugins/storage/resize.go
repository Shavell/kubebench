package storage

import (
	"context"
	"encoding/json"
	"net/http"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// ResizeRequest is the body of PATCH /pvcs/{ns}/{name}/resize.
type ResizeRequest struct {
	Size string `json:"size"`
}

// Why a claim cannot be expanded (PVCSummary.ExpandBlocker); "" means it can.
const (
	blockerNotBound        = "not_bound"
	blockerNoClass         = "no_class"
	blockerClassMissing    = "class_missing"
	blockerClassUnreadable = "class_unreadable"
	blockerNotAllowed      = "not_allowed"
)

func classBlocker(allowExpansion *bool) string {
	if allowExpansion == nil || !*allowExpansion {
		return blockerNotAllowed
	}
	return ""
}

func expandBlocker(pvc *corev1.PersistentVolumeClaim, classes map[string]string) string {
	if pvc.Status.Phase != corev1.ClaimBound {
		return blockerNotBound
	}
	class := ""
	if pvc.Spec.StorageClassName != nil {
		class = *pvc.Spec.StorageClassName
	}
	if class == "" {
		return blockerNoClass
	}
	blocker, ok := classes[class]
	if !ok {
		return blockerClassMissing
	}
	return blocker
}

// blockerReason explains a blocker to API clients.
func blockerReason(pvc *corev1.PersistentVolumeClaim, blocker string) *reason.Error {
	switch blocker {
	case blockerNotBound:
		return reason.New(reasonNotBound, reason.Params{"phase": phaseOr(string(pvc.Status.Phase), "Pending")})
	case blockerNoClass:
		return reason.New(reasonNoClass, nil)
	case blockerClassMissing:
		return reason.New(reasonClassMissing, reason.Params{"class": *pvc.Spec.StorageClassName})
	default:
		return reason.New(reasonNotExpandable, reason.Params{"class": *pvc.Spec.StorageClassName})
	}
}

// resizePVC serves PATCH /pvcs/{ns}/{name}/resize: it raises the claim's
// storage request, which the volume's driver then expands. Volumes only
// grow, and only when their class allows expansion.
func resizePVC(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	ns, name := r.PathValue("ns"), r.PathValue("name")
	var req ResizeRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	size, err := storageSize("size", req.Size)
	if err != nil {
		writeErr(w, err)
		return
	}
	updated, from, err := resize(r.Context(), c.Runtime, ns, name, size)
	if err != nil {
		writeErr(w, err)
		return
	}
	if c.SetAudit != nil {
		c.SetAudit("", auditJSON(map[string]any{"from": from.String(), "to": size.String()}))
	}
	plugin.WriteJSON(w, updated)
}

// resize checks and patches the claim, returning its summary and former request.
func resize(ctx context.Context, rt *kube.Runtime, ns, name string, size resource.Quantity) (*PVCSummary, resource.Quantity, error) {
	claims := rt.CS.CoreV1().PersistentVolumeClaims(ns)
	pvc, err := claims.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, resource.Quantity{}, err
	}
	current := requested(pvc)
	if size.Cmp(current) <= 0 {
		return nil, current, invalidField("size", reasonShrinkRequest, reason.Params{"size": current.String()})
	}
	if capacity, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok && size.Cmp(capacity) <= 0 {
		return nil, current, invalidField("size", reasonShrinkCapacity, reason.Params{"size": capacity.String()})
	}
	classes := map[string]string{}
	if class := pvc.Spec.StorageClassName; class != nil && *class != "" {
		sc, err := rt.CS.StorageV1().StorageClasses().Get(ctx, *class, metav1.GetOptions{})
		switch {
		case err == nil:
			classes[sc.Name] = classBlocker(sc.AllowVolumeExpansion)
		case !apierrors.IsNotFound(err):
			return nil, current, err
		}
	}
	if blocker := expandBlocker(pvc, classes); blocker != "" {
		return nil, current, &conflictErr{blockerReason(pvc, blocker)}
	}
	// The resourceVersion makes the patch fail with a conflict if the claim
	// changed since it was checked.
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": pvc.ResourceVersion},
		"spec":     map[string]any{"resources": map[string]any{"requests": map[string]string{"storage": size.String()}}},
	})
	if err != nil {
		return nil, current, err
	}
	updated, err := claims.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: fieldManager})
	if err != nil {
		return nil, current, err
	}
	summary := summarizePVC(updated, classes)
	return &summary, current, nil
}
