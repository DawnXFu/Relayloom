package resources

type RoutingRule struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	RuleSetIDs []string `json:"ruleSetIds"`
	Outbound   Ref      `json:"outbound"`
	Final      bool     `json:"isFinal"`
}

type EmbeddedRouting struct {
	Rules []RoutingRule `json:"rules"`
}
