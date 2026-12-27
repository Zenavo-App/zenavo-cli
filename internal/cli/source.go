package cli

import (
	"flag"
	"fmt"
	"strings"
)

// gitOnly are the source settings that apply to Git sources only; switching a service to an image drops them.
var gitOnly = []string{"git", "upload", "target", "build_args", "zbpack", "watch_paths", "auto_deploy"}

func serviceSourceCmd() *command {
	var image, tag, git, branch string
	var deploy bool
	return &command{
		name: "source", summary: "Show or change a service's source: its image or tag, or its Git repository or branch",
		help: `Without flags, shows the service's source. With them, changes it as the console's Settings → Source
does and saves the configuration; pass --deploy to deploy the service right away.

  zenavo service source --service mailsail
  zenavo service source --tag 0.0.2 --service mailsail --deploy
  zenavo service source --image ghcr.io/acme/api:2.1 --service api
  zenavo service source --branch release --service web
  zenavo service source --git acme/web --branch main --service web

--tag keeps the image's repository and changes only its tag. --branch takes a branch or tag of the
service's repository. Switching a service from Git to an image drops its build settings.`,
		flags: func(fs *flag.FlagSet) {
			fs.StringVar(&image, "image", "", "use this Docker `image`")
			fs.StringVar(&tag, "tag", "", "keep the image and change its `tag`")
			fs.StringVar(&git, "git", "", "build from this Git `repository` (URL or owner/name)")
			fs.StringVar(&branch, "branch", "", "the Git `branch` or tag to build")
			fs.BoolVar(&deploy, "deploy", false, "deploy the service after saving")
		},
		run: func(a *App, _ *flag.FlagSet, args []string) error {
			if err := maxArgs(args, 0); err != nil {
				return err
			}
			given := 0
			for _, v := range []string{image, tag, git} {
				if v != "" {
					given++
				}
			}
			switch {
			case given > 1:
				return usagef("give one of --image, --tag or --git")
			case branch != "" && (image != "" || tag != ""):
				return usagef("--branch applies to Git sources, not images")
			case given == 0 && branch == "" && deploy:
				return usagef("nothing to change; to deploy as is, run zenavo service deploy")
			case strings.ContainsAny(image+tag+git+branch, " \t\r\n"):
				return usagef("source values cannot contain spaces")
			case tag != "" && strings.ContainsAny(tag, ":/@"):
				return usagef("--tag takes only the tag, such as 0.0.2; use --image for a whole reference")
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
			src, _ := svc["source"].(map[string]any)
			if src == nil {
				src = map[string]any{}
			}
			before := sourceText(src)
			if given == 0 && branch == "" {
				fmt.Fprintln(a.Out, before)
				return nil
			}

			curImage, _ := src["image"].(string)
			curGit, _ := src["git"].(string)
			switch {
			case tag != "":
				if curImage == "" {
					return fmt.Errorf("service %s is not built from an image; use --image", name)
				}
				image = withTag(curImage, tag)
				fallthrough
			case image != "":
				for _, k := range gitOnly {
					delete(src, k)
				}
				src["image"] = image
			default: // --git and/or --branch
				if git == "" && curGit == "" {
					return fmt.Errorf("service %s is not built from Git; give the repository with --git", name)
				}
				if git != "" {
					git = gitURL(git)
				} else {
					git = curGit
				}
				if branch == "" {
					var refs struct {
						URL           string `json:"url"`
						DefaultBranch string `json:"default_branch"`
					}
					if err := a.post("/git/refs", map[string]string{"url": git}, &refs); err != nil {
						return fmt.Errorf("could not read the repository's branches (%w); pass --branch", err)
					}
					branch = refs.DefaultBranch
					if refs.URL != "" {
						git = refs.URL
					}
				}
				delete(src, "image")
				delete(src, "upload")
				src["git"], src["ref"] = git, branch
				if _, ok := src["context"]; !ok {
					src["context"] = "."
				}
				if _, ok := src["dockerfile"]; !ok {
					src["dockerfile"] = "Dockerfile"
				}
			}
			after := sourceText(src)
			if after == before {
				a.info("%s already uses %s", name, after)
				if !deploy {
					return nil
				}
				return a.startDeploy(p, name, false, false)
			}
			svc["source"] = src
			if err := a.saveManifest(m); err != nil {
				return err
			}
			a.info("Source of %s: %s → %s", name, before, after)
			if deploy {
				return a.startDeploy(p, name, false, false)
			}
			a.info("Apply with: zenavo service deploy %s", name)
			return nil
		},
	}
}

// sourceText describes a source in one line.
func sourceText(src map[string]any) string {
	if v, _ := src["image"].(string); v != "" {
		return v
	}
	if v, _ := src["git"].(string); v != "" {
		if ref, _ := src["ref"].(string); ref != "" {
			return v + " @ " + ref
		}
		return v
	}
	if v, _ := src["upload"].(string); v != "" {
		return "uploaded source " + v
	}
	return "no source"
}

// withTag replaces an image reference's tag (and drops any digest): ghcr.io:443/acme/app:1@sha256:… → ghcr.io:443/acme/app:<tag>.
func withTag(ref, tag string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	return ref + ":" + tag
}
