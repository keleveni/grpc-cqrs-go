package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
)

func main() {
	root := flag.String("root", ".", "検査対象のプロジェクトルート")
	ruleFilter := flag.String("rule", "", "特定のルール ID のみ実行する（空なら全ルール）")
	listRules := flag.Bool("list", false, "有効なルール一覧を表示して終了する")
	flag.Parse()

	rules := allRules()

	if *listRules {
		for _, r := range rules {
			fmt.Printf("%-36s %s\n", r.ID, r.Summary)
		}
		return
	}

	if *ruleFilter != "" {
		var filtered []Rule
		for _, r := range rules {
			if r.ID == *ruleFilter {
				filtered = append(filtered, r)
			}
		}
		if len(filtered) == 0 {
			fmt.Fprintf(os.Stderr, "archlint: unknown rule %q\n", *ruleFilter)
			os.Exit(2)
		}
		rules = filtered
	}

	repo, err := loadRepo(*root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "archlint: %v\n", err)
		os.Exit(2)
	}

	violations := runRules(repo, rules)
	sort.Slice(violations, func(i, j int) bool {
		if violations[i].File != violations[j].File {
			return violations[i].File < violations[j].File
		}
		if violations[i].Line != violations[j].Line {
			return violations[i].Line < violations[j].Line
		}
		return violations[i].Rule < violations[j].Rule
	})

	for _, v := range violations {
		fmt.Fprintln(os.Stderr, v.String())
	}

	if len(violations) > 0 {
		os.Exit(1)
	}
}
