package cli

import (
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/Zenavo-App/zenavo-cli/internal/api"
)

// NodePort range: public ports here need no approval; others are special ports (zenavo team special-ports).
const nodePortMin, nodePortMax = 30000, 32767

// parsePortSpec reads port[/http|tcp|udp][:public]: 8080, 5432/tcp, 2525/tcp:25. A public port publishes a TCP or
// UDP port on the server's address.
func parsePortSpec(f string) (portRow, error) {
	spec, public, hasPublic := strings.Cut(f, ":")
	num, typ, hasType := strings.Cut(spec, "/")
	n, err := strconv.Atoi(num)
	if err != nil || n < 1 || n > 65535 {
		return portRow{}, usagef("--port needs a number from 1 to 65535, got %q", f)
	}
	t := defaultType(n)
	if hasType {
		t = strings.ToUpper(typ)
		if t != "HTTP" && t != "TCP" && t != "UDP" {
			return portRow{}, usagef("--port type must be http, tcp or udp, got %q", typ)
		}
	}
	row := portRow{port: n, typ: t}
	if hasPublic {
		pub, err := strconv.Atoi(public)
		if err != nil || pub < 1 || pub > 65535 {
			return portRow{}, usagef("the public port of %q must be a number from 1 to 65535", f)
		}
		if t == "HTTP" {
			return portRow{}, usagef("HTTP ports get a domain instead of a public port; publish a TCP or UDP port: %d/tcp:%d", n, pub)
		}
		row.publish = &pub
	}
	return row, nil
}

// specialPort reports whether a public port needs approval.
func specialPort(n int) bool { return n < nodePortMin || n > nodePortMax }

func servicePublishCmd() *command {
	var private bool
	return &command{
		name: "publish", args: "<port[/tcp|udp][:public]>", summary: "Publish a service's TCP or UDP port on the server, or keep it private",
		help: `Publishes the port on the server's address, as the console's Public port does, and saves the
configuration; deploy the service to apply it. A port the service does not have yet is added.

  zenavo service publish 5432:31432 --service postgresql
  zenavo service publish 2525/tcp:25 --service mail     (a special port; needs approval)
  zenavo service publish 5432 --private

Public ports in 30000–32767 need nothing more. Others, such as 25 for SMTP, are special ports, which
your team must be approved for first: see zenavo team special-ports.`,
		flags: func(fs *flag.FlagSet) {
			fs.BoolVar(&private, "private", false, "stop publishing the port")
		},
		run: func(a *App, _ *flag.FlagSet, args []string) error {
			if len(args) != 1 {
				return usagef("give the port: 2525/tcp:25")
			}
			row, err := parsePortSpec(args[0])
			if err != nil {
				return err
			}
			if private == (row.publish != nil) {
				return usagef("give a public port (%d:31000), or --private to stop publishing", row.port)
			}
			p, err := a.currentProject()
			if err != nil {
				return err
			}
			name, err := a.currentService(p)
			if err != nil {
				return err
			}
			m, err := a.loadManifest(p)
			if err != nil {
				return err
			}
			svc, err := m.service(name)
			if err != nil {
				return err
			}
			typed := strings.Contains(strings.SplitN(args[0], ":", 2)[0], "/")
			ports, _ := svc["ports"].([]any)
			var port map[string]any
			// The port of that number, of that type when one was given and the service has both (DNS on TCP and UDP).
			for _, raw := range ports {
				pt, ok := raw.(map[string]any)
				if ok && fmt.Sprint(pt["port"]) == strconv.Itoa(row.port) && (port == nil || typed && pt["type"] == row.typ) {
					port = pt
				}
			}
			switch {
			case port == nil && private:
				return fmt.Errorf("service %s has no port %d", name, row.port)
			case port == nil:
				if row.typ == "HTTP" {
					return usagef("say whether port %d is TCP or UDP: %d/tcp:%d", row.port, row.port, *row.publish)
				}
				spec := portSpecs([]portRow{row})[0].(map[string]any)
				spec["id"] = freePortID(ports, spec["id"].(string))
				svc["ports"] = append(ports, spec)
			case port["type"] == "HTTP":
				return fmt.Errorf("port %d of %s is HTTP, which gets a domain instead (zenavo domain add)", row.port, name)
			case private:
				port["publish"] = nil
			default:
				port["publish"] = *row.publish
			}
			if err := a.saveManifest(m); err != nil {
				return err
			}
			if private {
				a.info("Port %d of %s is private now. Apply with: zenavo deploy %s", row.port, name, name)
			} else {
				a.info("Port %d of %s is published as %d. Apply with: zenavo deploy %s", row.port, name, *row.publish, name)
			}
			return nil
		},
	}
}

// freePortID is id, or id with x appended until no port of ports has it.
func freePortID(ports []any, id string) string {
	used := map[string]bool{}
	for _, raw := range ports {
		if pt, ok := raw.(map[string]any); ok {
			used[fmt.Sprint(pt["id"])] = true
		}
	}
	for used[id] {
		id += "x"
	}
	return id
}

// specialPortsView is GET /teams/{tid}/special-ports.
type specialPortsView struct {
	Approved []int `json:"approved"`
	Requests []struct {
		ID      string  `json:"id"`
		Ports   []int   `json:"ports"`
		Reason  string  `json:"reason"`
		Status  string  `json:"status"`
		Created string  `json:"created"`
		Note    string  `json:"note"`
		Decided *string `json:"decided_at"`
	} `json:"requests"`
	Docs string `json:"docs"`
}

func specialPortsCmd() *command {
	var reason string
	show := func(a *App, v *specialPortsView) error {
		if a.jsonOut {
			return a.printJSON(v)
		}
		if len(v.Approved) == 0 {
			fmt.Fprintln(a.Out, "Approved special ports: none")
		} else {
			fmt.Fprintln(a.Out, "Approved special ports:", intList(v.Approved))
		}
		if len(v.Requests) > 0 {
			fmt.Fprintln(a.Out)
			rows := [][]string{}
			for _, r := range v.Requests {
				rows = append(rows, []string{intList(r.Ports), r.Status, r.Created[:min(10, len(r.Created))], r.Note})
			}
			if err := a.table(nil, []string{"PORTS", "STATUS", "ASKED", "NOTE"}, rows); err != nil {
				return err
			}
		}
		return nil
	}
	return &command{
		name: "special-ports", summary: "Show and ask for special ports, such as 25 for SMTP",
		help: `Public ports outside 30000–32767, such as 25 for SMTP, are special ports: a project publishes one
only once Zenavo approved your team for it. Ask with a reason; team admins and owners ask.

  zenavo team special-ports ls
  zenavo team special-ports request 25 --reason "Inbound mail for our Mailsail server"`,
		sub: []*command{
			{
				name: "ls", aliases: []string{"list"}, summary: "Show the team's approved special ports and requests",
				run: func(a *App, _ *flag.FlagSet, args []string) error {
					if err := noArgs(args); err != nil {
						return err
					}
					tid, err := a.teamID()
					if err != nil {
						return err
					}
					var v specialPortsView
					if err := a.get("/teams/"+api.P(tid)+"/special-ports", &v); err != nil {
						return err
					}
					return show(a, &v)
				},
			},
			{
				name: "request", args: "<port>...", summary: "Ask for special ports",
				flags: func(fs *flag.FlagSet) {
					fs.StringVar(&reason, "reason", "", "what the ports are for, for the reviewer (required)")
				},
				run: func(a *App, _ *flag.FlagSet, args []string) error {
					if len(args) == 0 {
						return usagef("give the ports to ask for: 25")
					}
					var ports []int
					for _, s := range args {
						n, err := strconv.Atoi(s)
						if err != nil || n < 1 || n > 65535 {
							return usagef("ports are numbers from 1 to 65535, got %q", s)
						}
						if !specialPort(n) {
							return usagef("port %d is in 30000–32767, which needs no approval", n)
						}
						ports = append(ports, n)
					}
					if strings.TrimSpace(reason) == "" {
						return usagef("say what the ports are for with --reason")
					}
					tid, err := a.teamID()
					if err != nil {
						return err
					}
					var v specialPortsView
					if err := a.post("/teams/"+api.P(tid)+"/special-ports", map[string]any{"ports": ports, "reason": reason}, &v); err != nil {
						return err
					}
					if !a.jsonOut {
						a.info("Asked for port %s. You will see the answer here and under Team settings → Special ports.", intList(ports))
					}
					return show(a, &v)
				},
			},
		},
	}
}

func intList(ports []int) string {
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}
