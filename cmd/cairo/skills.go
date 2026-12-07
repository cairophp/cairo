package main

import (
	"errors"
	"flag"
	"fmt"

	"github.com/cairophp/cairo/internal/skills"
)

// publishSkills writes the skills that tell coding agents how to build on
// this release of Cairo into the app in the working directory, and those of
// the frameworks the developer names.
func publishSkills(args []string) error {
	if len(args) == 0 || args[0] != "publish" {
		usage()
		return errors.New("skills: the command is cairo skills publish")
	}
	fs := flag.NewFlagSet("skills publish", flag.ContinueOnError)
	laravel := fs.Bool("laravel", false, "add the skill for a Laravel app (cairophp/laravel, cairophp/laravel-octane)")
	symfony := fs.Bool("symfony", false, "add the skill for a Symfony app (cairophp/symfony-runtime)")
	var dirs multiFlag
	fs.Var(&dirs, "dir", "write into this skills directory instead of .agents/skills and .claude/skills (repeatable)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("cairo skills publish takes no argument: %q", fs.Arg(0))
	}
	var frameworks []skills.Framework
	if *laravel {
		frameworks = append(frameworks, skills.Laravel)
	}
	if *symfony {
		frameworks = append(frameworks, skills.Symfony)
	}
	if len(dirs) == 0 {
		dirs = skills.Dirs
	}
	written, err := skills.Publish(dirs, frameworks, version)
	for _, dir := range written {
		fmt.Println(dir)
	}
	return err
}
