package cmd

import (
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "koti",
	Short: "Koti: Command the cluster, stay in one terminal.",
	Long:  `Koti is a keyboard-driven TUI for managing clusters of servers over SSH.`,
}

func Execute() {
	if shouldRouteToConnect(os.Args[1:]) {
		rootCmd.SetArgs(append([]string{"connect"}, os.Args[1:]...))
	}
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func shouldRouteToConnect(args []string) bool {
	if len(args) == 0 {
		return false
	}
	first := args[0]
	if strings.HasPrefix(first, "-") {
		return false
	}
	for _, c := range rootCmd.Commands() {
		if c.Name() == first {
			return false
		}
		for _, a := range c.Aliases {
			if a == first {
				return false
			}
		}
	}
	return true
}

func init() {
	rootCmd.AddCommand(connectCmd)
	rootCmd.AddCommand(logsCmd)
	rootCmd.AddCommand(replayCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(doctorCmd)
	rootCmd.AddCommand(versionCmd)
}
