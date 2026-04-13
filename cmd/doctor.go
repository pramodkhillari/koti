package cmd

import (
	"fmt"
	"net"
	"os"
	"time"

	"github.com/khillaripramod/koti/internal/config"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Run environment and connectivity diagnostics",
	RunE:  runDoctor,
}

var doctorHostsFile string

func init() {
	doctorCmd.Flags().StringVarP(&doctorHostsFile, "hosts-file", "f", "", "Hosts file to test TCP connectivity")
}

func runDoctor(cmd *cobra.Command, args []string) error {
	allOK := true
	check := func(name string, pass bool, msg string) {
		if pass {
			fmt.Printf("  ✓ %s\n", name)
		} else {
			fmt.Printf("  ✗ %s: %s\n", name, msg)
			allOK = false
		}
	}

	fmt.Println("Koti Doctor")
	fmt.Println("===========")

	home, _ := os.UserHomeDir()

	// SSH identity
	keyPath := home + "/.ssh/id_ed25519"
	_, err := os.Stat(keyPath)
	if os.IsNotExist(err) {
		keyPath = home + "/.ssh/id_rsa"
		_, err = os.Stat(keyPath)
	}
	check("SSH identity file exists", err == nil, keyPath+" not found")

	// known_hosts
	khPath := home + "/.ssh/known_hosts"
	_, khErr := os.Stat(khPath)
	check("known_hosts readable", khErr == nil, khPath+" not found")

	// log dir writable
	logDir := home + "/.local/share/koti/logs"
	mkdirErr := os.MkdirAll(logDir, 0o700)
	mkdirMsg := ""
	if mkdirErr != nil {
		mkdirMsg = mkdirErr.Error()
	}
	check("Log directory writable", mkdirErr == nil, mkdirMsg)

	// host connectivity
	if doctorHostsFile != "" {
		cfg, _ := config.Load()
		hosts, resolveErr := config.ResolveHosts(cfg, doctorHostsFile, nil, nil)
		if resolveErr == nil {
			for _, h := range hosts {
				port := h.Port
				if port == 0 {
					port = 22
				}
				addr := fmt.Sprintf("%s:%d", h.Addr, port)
				conn, dialErr := net.DialTimeout("tcp", addr, 3*time.Second)
				if dialErr == nil {
					conn.Close()
				}
				dialMsg := ""
				if dialErr != nil {
					dialMsg = dialErr.Error()
				}
				check("TCP reachable "+h.Name, dialErr == nil, dialMsg)
			}
		}
	}

	if allOK {
		fmt.Println("\nAll checks passed.")
	} else {
		fmt.Println("\nSome checks failed.")
	}
	return nil
}
