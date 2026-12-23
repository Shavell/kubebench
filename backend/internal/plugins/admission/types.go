package admission

import "kubebench/internal/reason"

// Engine is one policy engine of the overview. Served says whether the
// cluster serves its policy resources; Error explains a list that failed
// (ErrorReason and ErrorParams translate it, §3.3).
type Engine struct {
	ID          string        `json:"id"`
	Served      bool          `json:"served"`
	APIVersion  string        `json:"apiVersion"`
	Error       string        `json:"error,omitempty"`
	ErrorReason string        `json:"errorReason,omitempty"`
	ErrorParams reason.Params `json:"errorParams,omitempty"`
}

// Policy states.
const (
	stateReady    = "Ready"
	stateNotReady = "NotReady"
	stateUnbound  = "Unbound"
	stateUnknown  = "Unknown"
)

// Policy is a policy of any engine in one shape. Status is Ready,
// NotReady, Unbound (an admission policy without bindings: it does
// nothing) or Unknown; Message explains a state that is not Ready.
// Actions are what a violation does (Deny, Warn, Audit; Enforce, Audit;
// deny, dryrun, warn). Bindings, Violations and Constraints are null where
// they do not apply; a template's Constraints is also null when the
// constraints of its kind could not be listed.
type Policy struct {
	Engine      string   `json:"engine"`
	Group       string   `json:"group"`
	Resource    string   `json:"resource"`
	Kind        string   `json:"kind"`
	APIVersion  string   `json:"apiVersion"`
	Namespace   string   `json:"namespace"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Message     string   `json:"message"`
	Actions     []string `json:"actions"`
	Rules       int      `json:"rules"`
	Targets     []string `json:"targets"`
	Bindings    *int     `json:"bindings"`
	Violations  *int64   `json:"violations"`
	Constraints *int     `json:"constraints"`
	Age         string   `json:"age"`
}

// Binding binds a ValidatingAdmissionPolicy or MutatingAdmissionPolicy.
type Binding struct {
	Engine     string   `json:"engine"`
	Resource   string   `json:"resource"`
	Kind       string   `json:"kind"`
	APIVersion string   `json:"apiVersion"`
	Name       string   `json:"name"`
	Policy     string   `json:"policy"`
	Actions    []string `json:"actions"`
	ParamRef   string   `json:"paramRef"`
	Scoped     bool     `json:"scoped"`
	Age        string   `json:"age"`
}

// Webhook is an admission webhook configuration (the core catalog's
// mutating/validatingwebhookconfigurations).
type Webhook struct {
	Resource        string   `json:"resource"`
	Kind            string   `json:"kind"`
	Name            string   `json:"name"`
	Webhooks        int      `json:"webhooks"`
	FailurePolicies []string `json:"failurePolicies"`
	Targets         []string `json:"targets"`
	Age             string   `json:"age"`
}

// ReportSummary sums the policy reports of one namespace ("" for the
// cluster-scoped reports) up.
type ReportSummary struct {
	Namespace string `json:"namespace"`
	Reports   int    `json:"reports"`
	Pass      int64  `json:"pass"`
	Fail      int64  `json:"fail"`
	Warn      int64  `json:"warn"`
	Error     int64  `json:"error"`
	Skip      int64  `json:"skip"`
}

// Overview is GET /overview. WebhooksError explains a webhook
// configuration list that failed (the webhooks of the other kind are
// still listed); WebhooksErrorReason and WebhooksErrorParams translate it.
type Overview struct {
	Engines             []Engine        `json:"engines"`
	Policies            []Policy        `json:"policies"`
	Bindings            []Binding       `json:"bindings"`
	Webhooks            []Webhook       `json:"webhooks"`
	WebhooksError       string          `json:"webhooksError,omitempty"`
	WebhooksErrorReason string          `json:"webhooksErrorReason,omitempty"`
	WebhooksErrorParams reason.Params   `json:"webhooksErrorParams,omitempty"`
	Reports             []ReportSummary `json:"reports"`
}

// Violation is one object a policy reported as violating it.
type Violation struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Message   string `json:"message"`
	Action    string `json:"action"`
	Rule      string `json:"rule,omitempty"`
}

// Rule is one rule of a policy: a CEL validation or mutation, a Kyverno
// rule, a Gatekeeper target.
type Rule struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Detail  string `json:"detail"`
	Message string `json:"message"`
}

// PolicyDetail is GET /policies/{group}/{resource}/{name}. Violations are
// at most maxViolations; Truncated says more were reported.
type PolicyDetail struct {
	Policy
	PolicyRules   []Rule      `json:"ruleList"`
	BindingList   []Binding   `json:"bindingList"`
	Constraints   []Policy    `json:"constraintList"`
	ViolationList []Violation `json:"violationList"`
	Truncated     bool        `json:"truncated"`
}

// maxViolations bounds the violations of a policy detail.
const maxViolations = 200
