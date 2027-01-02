// Package firewall provides a unified interface over ufw, nftables, and iptables.
// Detection is automatic — whichever tool is active on the host is used.
package firewall

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

// execPrivileged runs a firewall-modifying command.
// When running as root (the normal case for webux.service) it executes
// directly. Otherwise it attempts passwordless sudo (-n); if that also
// fails it surfaces a clear "run webux as root" message.
func execPrivileged(name string, args ...string) ([]byte, error) {
	if os.Geteuid() == 0 {
		return exec.Command(name, args...).CombinedOutput()
	}
	out, err := exec.Command("sudo", append([]string{"-n", name}, args...)...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "password") || strings.Contains(msg, "sudoers") || msg == "" {
			return nil, fmt.Errorf("%s requires root — run webux as root (the webux.service runs as root automatically; for dev use: sudo webux)", name)
		}
		return out, err
	}
	return out, nil
}

// Backend identifies which firewall tool is managing rules.
type Backend string

const (
	BackendUFW      Backend = "ufw"
	BackendNFTables Backend = "nftables"
	BackendIPTables Backend = "iptables"
	BackendNone     Backend = "none"
)

// Rule represents a single firewall rule in a normalised form.
type Rule struct {
	ID       string `json:"id"`        // rule number or nft handle
	Chain    string `json:"chain"`     // INPUT, OUTPUT, FORWARD, or nft chain name
	Table    string `json:"table"`     // filter, nat, mangle (iptables) or nft table
	Action   string `json:"action"`    // ACCEPT, DROP, REJECT, allow, deny
	Protocol string `json:"protocol"`  // tcp, udp, any
	SrcIP    string `json:"src_ip"`
	DstIP    string `json:"dst_ip"`
	Port     string `json:"port"`
	Comment  string `json:"comment"`
	Raw      string `json:"raw"` // original line as-is, for display
}

// Status is the overall firewall status.
type Status struct {
	Backend  Backend  `json:"backend"`
	Active   bool     `json:"active"`
	Rules    []Rule   `json:"rules"`
	RawLines []string `json:"raw_lines"` // unprocessed output for display
}

// Manager detects and operates the active firewall.
type Manager struct {
	mu      sync.RWMutex
	backend Backend
}

func (m *Manager) getBackend() Backend {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.backend
}

func (m *Manager) setBackend(b Backend) {
	m.mu.Lock()
	m.backend = b
	m.mu.Unlock()
}

// NewManager detects the active firewall backend.
func NewManager() *Manager {
	return &Manager{backend: detectBackend()}
}

func detectBackend() Backend {
	// UFW: check if active (not just installed)
	if commandExists("ufw") {
		out, err := exec.Command("ufw", "status").Output()
		if err == nil && strings.Contains(string(out), "Status: active") {
			// On Arch/CachyOS, UFW wraps nftables. Detect this by checking
			// whether the live nftables ruleset already contains UFW chains.
			// If so, prefer nftables directly — UFW's write path is often
			// blocked by AppArmor even as root on these systems.
			if commandExists("nft") {
				if nftOut, nftErr := exec.Command("nft", "list", "ruleset").Output(); nftErr == nil {
					if strings.Contains(string(nftOut), "ufw") {
						return BackendNFTables
					}
				}
			}
			return BackendUFW
		}
		// UFW installed but inactive — still use it as the interface
		if err == nil {
			return BackendUFW
		}
	}
	// nftables
	if commandExists("nft") {
		if out, err := exec.Command("nft", "list", "ruleset").Output(); err == nil && len(out) > 10 {
			return BackendNFTables
		}
	}
	// iptables fallback
	if commandExists("iptables") {
		return BackendIPTables
	}
	return BackendNone
}

// GetStatus returns the complete firewall status and all rules.
func (m *Manager) GetStatus() (*Status, error) {
	switch m.getBackend() {
	case BackendUFW:
		return m.ufwStatus()
	case BackendNFTables:
		return m.nftStatus()
	case BackendIPTables:
		return m.iptablesStatus()
	default:
		return &Status{Backend: BackendNone, Active: false}, nil
	}
}

// AddRule adds a firewall rule. Returns the CLI equivalent.
func (m *Manager) AddRule(rule Rule) (string, error) {
	switch m.getBackend() {
	case BackendUFW:
		cmd, err := m.ufwAllow(rule)
		if err != nil {
			// UFW can fail on Arch/CachyOS even as root (AppArmor restricts
			// Python writing /etc/ufw/user.rules). Fall through to nftables or
			// iptables if available — on Arch, UFW wraps nftables anyway.
			// Also switch the Manager's backend so GetStatus() picks up the rules.
			if commandExists("nft") {
				cmd, err = m.nftAdd(rule)
				if err == nil {
					m.setBackend(BackendNFTables)
				}
				return cmd, err
			}
			if commandExists("iptables") {
				cmd, err = m.iptablesAdd(rule)
				if err == nil {
					m.setBackend(BackendIPTables)
				}
				return cmd, err
			}
		}
		return cmd, err
	case BackendNFTables:
		return m.nftAdd(rule)
	case BackendIPTables:
		return m.iptablesAdd(rule)
	default:
		return "", fmt.Errorf("no firewall backend detected")
	}
}

// DeleteRule removes a rule by its ID. Returns the CLI equivalent.
func (m *Manager) DeleteRule(id string) (string, error) {
	switch m.getBackend() {
	case BackendUFW:
		cmd := fmt.Sprintf("ufw delete %s", id)
		if out, err := execPrivileged("ufw", "delete", id); err != nil {
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return "", fmt.Errorf("ufw delete: %s", msg)
			}
			return "", fmt.Errorf("ufw delete: %w", err)
		}
		return cmd, nil
	case BackendNFTables:
		// id format: "table family chain handle"
		parts := strings.Fields(id)
		if len(parts) < 4 {
			return "", fmt.Errorf("invalid nft rule id: %s", id)
		}
		cmd := fmt.Sprintf("nft delete rule %s %s %s handle %s", parts[0], parts[1], parts[2], parts[3])
		args := []string{"delete", "rule", parts[0], parts[1], parts[2], "handle", parts[3]}
		if out, err := execPrivileged("nft", args...); err != nil {
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return "", fmt.Errorf("nft delete: %s", msg)
			}
			return "", fmt.Errorf("nft delete: %w", err)
		}
		return cmd, nil
	case BackendIPTables:
		cmd := fmt.Sprintf("iptables -D INPUT %s", id)
		if out, err := execPrivileged("iptables", "-D", "INPUT", id); err != nil {
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return "", fmt.Errorf("iptables delete: %s", msg)
			}
			return "", fmt.Errorf("iptables delete: %w", err)
		}
		return cmd, nil
	default:
		return "", fmt.Errorf("no firewall backend")
	}
}

// Enable activates the firewall. Returns the CLI equivalent.
func (m *Manager) Enable() (string, error) {
	switch m.getBackend() {
	case BackendUFW:
		if out, err := execPrivileged("ufw", "--force", "enable"); err != nil {
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return "", fmt.Errorf("%s", msg)
			}
			return "", err
		}
		return "ufw --force enable", nil
	default:
		return "", fmt.Errorf("enable not supported for %s via webux — manage manually", m.getBackend())
	}
}

// Disable deactivates the firewall. Returns the CLI equivalent.
func (m *Manager) Disable() (string, error) {
	switch m.getBackend() {
	case BackendUFW:
		if out, err := execPrivileged("ufw", "disable"); err != nil {
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return "", fmt.Errorf("%s", msg)
			}
			return "", err
		}
		return "ufw disable", nil
	default:
		return "", fmt.Errorf("disable not supported for %s via webux — manage manually", m.getBackend())
	}
}

// Backend returns the detected backend name.
func (m *Manager) Backend() Backend { return m.getBackend() }

// --- UFW --------------------------------------------------------------------

func (m *Manager) ufwStatus() (*Status, error) {
	out, err := exec.Command("ufw", "status", "verbose").Output()
	if err != nil {
		// ufw might not be installed or accessible
		return &Status{Backend: BackendUFW, Active: false}, nil
	}

	lines := strings.Split(string(out), "\n")
	status := &Status{Backend: BackendUFW, RawLines: lines}

	for _, line := range lines {
		if strings.HasPrefix(line, "Status:") {
			status.Active = strings.Contains(line, "active")
		}
	}

	// Get numbered rules for easy deletion
	numberedOut, _ := exec.Command("ufw", "status", "numbered").Output()
	status.Rules = parseUFWNumbered(string(numberedOut))
	status.RawLines = lines

	return status, nil
}

func parseUFWNumbered(out string) []Rule {
	var rules []Rule
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		// Lines look like: "[ 1] 22/tcp                     ALLOW IN    Anywhere"
		if !strings.HasPrefix(strings.TrimSpace(line), "[") {
			continue
		}
		// Extract rule number
		trimmed := strings.TrimSpace(line)
		endBracket := strings.Index(trimmed, "]")
		if endBracket < 0 {
			continue
		}
		num := strings.TrimSpace(trimmed[1:endBracket])
		rest := strings.TrimSpace(trimmed[endBracket+1:])

		fields := strings.Fields(rest)
		rule := Rule{
			ID:  num,
			Raw: line,
		}
		if len(fields) >= 1 {
			// Parse port/protocol
			portProto := fields[0]
			if strings.Contains(portProto, "/") {
				parts := strings.SplitN(portProto, "/", 2)
				rule.Port = parts[0]
				rule.Protocol = parts[1]
			} else {
				rule.Port = portProto
			}
		}
		if len(fields) >= 2 {
			rule.Action = fields[1]
		}
		if len(fields) >= 4 {
			rule.SrcIP = fields[3]
		}
		rules = append(rules, rule)
	}
	return rules
}

func (m *Manager) ufwAllow(rule Rule) (string, error) {
	action := "allow"
	if strings.ToLower(rule.Action) == "deny" || strings.ToLower(rule.Action) == "drop" {
		action = "deny"
	}

	var args []string
	args = append(args, action)

	// Explicit direction for OUTPUT rules (outbound blocking from Service Map).
	chain := strings.ToUpper(rule.Chain)
	if chain == "OUTPUT" {
		args = append(args, "out")
	} else if chain == "INPUT" {
		args = append(args, "in")
	}

	// Source and destination addresses.
	// Emit explicit "from any" for outbound rules so UFW doesn't misread direction.
	if rule.SrcIP != "" {
		args = append(args, "from", rule.SrcIP)
	} else if rule.DstIP != "" {
		args = append(args, "from", "any")
	}
	if rule.DstIP != "" {
		args = append(args, "to", rule.DstIP)
	}

	// Port + protocol.
	if rule.Port != "" {
		args = append(args, "port", rule.Port)
		if rule.Protocol != "" && rule.Protocol != "any" {
			args = append(args, "proto", rule.Protocol)
		}
	} else if rule.Protocol != "" && rule.Protocol != "any" {
		args = append(args, "proto", rule.Protocol)
	}

	// Omit "comment" — it can fail on some UFW/nftables combinations.
	// The CLI command is surfaced to the user via the API response instead.

	cmd := "ufw " + strings.Join(args, " ")
	if out, err := execPrivileged("ufw", args...); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return "", fmt.Errorf("ufw: %w", err)
		}
		return "", fmt.Errorf("ufw: %s", msg)
	}
	return cmd, nil
}

// --- nftables ---------------------------------------------------------------

func (m *Manager) nftStatus() (*Status, error) {
	// Use -a to include rule handles so DeleteRule can target them precisely.
	out, err := exec.Command("nft", "-a", "list", "ruleset").Output()
	if err != nil {
		// Older nft without -a — handles won't be present, deletion may fail.
		out, err = exec.Command("nft", "list", "ruleset").Output()
		if err != nil {
			return &Status{Backend: BackendNFTables, Active: false}, nil
		}
	}

	lines := strings.Split(string(out), "\n")
	rules := parseNFTRules(lines)

	return &Status{
		Backend:  BackendNFTables,
		Active:   true, // nftables is active whenever the binary works
		Rules:    rules,
		RawLines: lines,
	}, nil
}

var (
	nftRuleDstIP  = regexp.MustCompile(`ip daddr (\S+)`)
	nftRuleSrcIP  = regexp.MustCompile(`ip saddr (\S+)`)
	nftRuleDport  = regexp.MustCompile(`\b(tcp|udp|icmp)\s+dport\s+(\S+)`)
	nftRuleAction = regexp.MustCompile(`\b(accept|drop|reject)\b`)
	nftRuleHandle = regexp.MustCompile(`#\s*handle\s+(\d+)`)
)

func parseNFTRules(lines []string) []Rule {
	var rules []Rule
	var currentTable, currentChain, currentFamily string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Track table context — always, even inside UFW chains.
		if strings.HasPrefix(trimmed, "table") {
			parts := strings.Fields(trimmed)
			if len(parts) >= 3 {
				currentFamily = parts[1]
				currentTable = parts[2]
				currentChain = ""
			}
			continue
		}
		// Track chain context.
		if strings.HasPrefix(trimmed, "chain") {
			parts := strings.Fields(trimmed)
			if len(parts) >= 2 {
				currentChain = parts[1]
			}
			continue
		}

		// Skip UFW's own internal chains (ufw-before-output, ufw-after-input, …)
		if strings.HasPrefix(currentChain, "ufw") {
			continue
		}
		// Skip chain-type/policy declarations and structural lines.
		if strings.HasPrefix(trimmed, "type ") || trimmed == "{" || trimmed == "}" || trimmed == "" {
			continue
		}

		actionMatch := nftRuleAction.FindString(trimmed)
		if actionMatch == "" {
			continue
		}
		// Skip bare default-policy lines (no match criteria — just "accept" or "drop").
		hasCriteria := strings.Contains(trimmed, "daddr") ||
			strings.Contains(trimmed, "saddr") ||
			strings.Contains(trimmed, "dport") ||
			strings.Contains(trimmed, "sport")
		if !hasCriteria {
			continue
		}

		// Extract handle for deletion ("# handle N" at end of line).
		handle := ""
		if m := nftRuleHandle.FindStringSubmatch(trimmed); len(m) > 1 {
			handle = m[1]
		}

		rule := Rule{
			// ID format matches DeleteRule(): "<table> <family> <chain> <handle>"
			ID:     fmt.Sprintf("%s %s %s %s", currentTable, currentFamily, currentChain, handle),
			Table:  currentTable,
			Chain:  currentChain,
			Action: actionMatch,
			Raw:    line,
		}
		if m := nftRuleDstIP.FindStringSubmatch(trimmed); len(m) > 1 {
			rule.DstIP = m[1]
		}
		if m := nftRuleSrcIP.FindStringSubmatch(trimmed); len(m) > 1 {
			rule.SrcIP = m[1]
		}
		if m := nftRuleDport.FindStringSubmatch(trimmed); len(m) > 2 {
			rule.Protocol = m[1]
			rule.Port = m[2]
		}
		rules = append(rules, rule)
	}
	return rules
}

var (
	nftIdentRe        = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	nftPortRe         = regexp.MustCompile(`^\d{1,5}(-\d{1,5})?$`)
	nftIPRe           = regexp.MustCompile(`^[0-9a-fA-F:.]+(/\d{1,3})?$`)
	nftAllowedActions = map[string]bool{"accept": true, "drop": true, "reject": true}
	nftAllowedProtos  = map[string]bool{"tcp": true, "udp": true, "ip": true, "ip6": true, "inet": true}
)

// verdict maps the UI's ufw-style actions (allow/deny) to the netfilter
// verdicts iptables and nft expect (accept/drop); "" means accept.
func verdict(action string) string {
	switch a := strings.ToLower(strings.TrimSpace(action)); a {
	case "", "allow", "accept":
		return "accept"
	case "deny", "drop":
		return "drop"
	default:
		return a
	}
}

// nftEnsureChain ensures that the given nftables base chain exists,
// creating the table and chain if needed. "already exists" is treated
// as success so the call is safe to make before every rule insertion.
func nftEnsureChain(tableFamily, table, chain string) error {
	// Create table — ignore "already exists".
	execPrivileged("nft", "add", "table", tableFamily, table) //nolint:errcheck

	// hook name == chain name for the standard netfilter chains.
	out, err := execPrivileged("nft", "add", "chain", tableFamily, table, chain,
		"{", "type", "filter", "hook", chain, "priority", "0", ";", "policy", "accept", ";", "}")
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "already exists") || strings.Contains(msg, "File exists") {
			return nil
		}
		return fmt.Errorf("nft ensure chain %s %s %s: %s", tableFamily, table, chain, msg)
	}
	return nil
}

func (m *Manager) nftAdd(rule Rule) (string, error) {
	proto := strings.ToLower(rule.Protocol)
	if proto == "" {
		proto = "tcp"
	}
	if !nftAllowedProtos[proto] {
		return "", fmt.Errorf("nft: invalid protocol %q", proto)
	}

	table := rule.Table
	if table == "" {
		table = "filter"
	}
	tableFamily := "inet"
	// table may be "inet filter" — split if so
	if parts := strings.Fields(table); len(parts) == 2 {
		tableFamily = parts[0]
		table = parts[1]
	}
	if !nftIdentRe.MatchString(tableFamily) {
		return "", fmt.Errorf("nft: invalid table family %q", tableFamily)
	}
	if !nftIdentRe.MatchString(table) {
		return "", fmt.Errorf("nft: invalid table name %q", table)
	}

	chain := strings.ToLower(rule.Chain)
	if chain == "" {
		if rule.DstIP != "" {
			chain = "output"
		} else {
			chain = "input"
		}
	}
	if !nftIdentRe.MatchString(chain) {
		return "", fmt.Errorf("nft: invalid chain name %q", chain)
	}

	action := verdict(rule.Action)
	if !nftAllowedActions[action] {
		return "", fmt.Errorf("nft: invalid action %q", action)
	}

	if rule.Port != "" && !nftPortRe.MatchString(rule.Port) {
		return "", fmt.Errorf("nft: invalid port %q", rule.Port)
	}

	// Ensure the target table+chain exist before inserting — nftables starts
	// empty on Arch/CachyOS and the chain must be present as a base chain.
	if err := nftEnsureChain(tableFamily, table, chain); err != nil {
		return "", err
	}

	// Build structured argv — no shell involved
	args := []string{"add", "rule", tableFamily, table, chain}
	if rule.SrcIP != "" {
		if !nftIPRe.MatchString(rule.SrcIP) {
			return "", fmt.Errorf("nft: invalid src_ip %q", rule.SrcIP)
		}
		args = append(args, "ip", "saddr", rule.SrcIP)
	}
	if rule.DstIP != "" {
		if !nftIPRe.MatchString(rule.DstIP) {
			return "", fmt.Errorf("nft: invalid dst_ip %q", rule.DstIP)
		}
		args = append(args, "ip", "daddr", rule.DstIP)
	}
	if rule.Port != "" {
		args = append(args, proto, "dport", rule.Port)
	}
	args = append(args, action)

	cmd := "nft " + strings.Join(args, " ")
	if out, err := execPrivileged("nft", args...); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return "", fmt.Errorf("nft: %s", msg)
		}
		return "", fmt.Errorf("nft add rule: %w", err)
	}
	return cmd, nil
}

// --- iptables ---------------------------------------------------------------

func (m *Manager) iptablesStatus() (*Status, error) {
	out, err := exec.Command("iptables", "-L", "-n", "--line-numbers", "-v").Output()
	if err != nil {
		return &Status{Backend: BackendIPTables, Active: false}, nil
	}

	lines := strings.Split(string(out), "\n")
	rules := parseIPTablesLines(lines)

	return &Status{
		Backend:  BackendIPTables,
		Active:   true,
		Rules:    rules,
		RawLines: lines,
	}, nil
}

func parseIPTablesLines(lines []string) []Rule {
	var rules []Rule
	var currentChain string

	for _, line := range lines {
		if strings.HasPrefix(line, "Chain ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				currentChain = fields[1]
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		// num pkts bytes target prot opt in out source destination
		num := fields[0]
		if _, err := fmt.Sscanf(num, "%d", new(int)); err != nil {
			continue
		}
		rules = append(rules, Rule{
			ID:       num,
			Chain:    currentChain,
			Table:    "filter",
			Action:   fields[3],
			Protocol: fields[4],
			SrcIP:    fields[8],
			DstIP:    fields[9],
			Raw:      line,
		})
	}
	return rules
}

func (m *Manager) iptablesAdd(rule Rule) (string, error) {
	chain := strings.ToUpper(rule.Chain)
	if chain == "" {
		if rule.DstIP != "" {
			chain = "OUTPUT"
		} else {
			chain = "INPUT"
		}
	}
	action := strings.ToUpper(verdict(rule.Action))
	if !nftAllowedActions[strings.ToLower(action)] {
		return "", fmt.Errorf("iptables: invalid action %q", rule.Action)
	}

	args := []string{"-A", chain}
	if rule.Protocol != "" && rule.Protocol != "any" {
		args = append(args, "-p", rule.Protocol)
	}
	if rule.SrcIP != "" {
		args = append(args, "-s", rule.SrcIP)
	}
	if rule.DstIP != "" {
		args = append(args, "-d", rule.DstIP)
	}
	if rule.Port != "" {
		args = append(args, "--dport", rule.Port)
	}
	if rule.Comment != "" {
		args = append(args, "-m", "comment", "--comment", rule.Comment)
	}
	args = append(args, "-j", action)

	cmd := "iptables " + strings.Join(args, " ")
	if out, err := execPrivileged("iptables", args...); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return "", fmt.Errorf("iptables: %s", msg)
		}
		return "", fmt.Errorf("iptables: %w", err)
	}
	return cmd, nil
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// CLIEquivalentStatus returns the shell command to view firewall status.
func CLIEquivalentStatus(backend Backend) string {
	switch backend {
	case BackendUFW:
		return "ufw status verbose"
	case BackendNFTables:
		return "nft list ruleset"
	case BackendIPTables:
		return "iptables -L -n --line-numbers -v"
	default:
		return "# no firewall detected"
	}
}

// readFile is a helper used in tests.
func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}
