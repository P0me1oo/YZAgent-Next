package agentcli

import (
	"errors"
	"fmt"
	"os"
)

func runService(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: yz-agent service <status|start|stop|restart|enable|disable|logs>")
	}
	return runDetectedManagedService(args[0], os.Geteuid() != 0, args[1:]...)
}

func runUninstall(args []string) error {
	if err := ensureRoot("uninstall"); err != nil {
		return err
	}

	purge := false
	yes := false
	for _, a := range args {
		switch a {
		case "--purge":
			purge = true
		case "--yes", "-y":
			yes = true
		default:
			return fmt.Errorf("unknown uninstall option: %s", a)
		}
	}

	if !yes {
		fmt.Print("确认卸载？[y/N]：")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if answer != "y" && answer != "Y" {
			fmt.Println("已取消卸载")
			return nil
		}
	}

	var warnings []string
	unlock, err := lockInstallation(defaultInstallRoot)
	if err != nil {
		return err
	}
	defer unlock()

	paths, err := loadInstallPaths(defaultBinDirFile)
	if err != nil {
		return err
	}

	manager, err := detectServiceManager()
	if err != nil {
		return err
	}
	serviceFilePath, err := serviceFilePathFor(manager)
	if err != nil {
		return err
	}

	if fileExists(serviceFilePath) {
		if err := runManagedService(manager, "stop", false); err != nil {
			return fmt.Errorf("停止服务失败，保留程序和防火墙归属记录: %w", err)
		}
	}
	if fileExists(defaultConfigPath) {
		if err := cleanupInstallationFirewall(defaultConfigPath); err != nil {
			return fmt.Errorf("清理防火墙失败，保留程序和归属记录: %w", err)
		}
	}
	if fileExists(serviceFilePath) {
		if err := runManagedService(manager, "disable", false); err != nil {
			warnings = append(warnings, fmt.Sprintf("disable service: %v", err))
		}
		if err := os.Remove(serviceFilePath); err != nil {
			warnings = append(warnings, fmt.Sprintf("remove service file: %v", err))
		}
		_ = reloadServiceManager(manager)
	}

	// 仅删除已登记目录中的程序和管理入口，不删除用户选择的目录。
	for _, p := range []string{paths.binary(), defaultSymlinkPath, defaultBinDirFile} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			warnings = append(warnings, fmt.Sprintf("remove %s: %v", p, err))
		}
	}

	if purge {
		if err := os.RemoveAll(defaultInstallRoot); err != nil {
			warnings = append(warnings, fmt.Sprintf("remove %s: %v", defaultInstallRoot, err))
		} else {
			fmt.Printf("已删除安装数据目录：%s\n", defaultInstallRoot)
		}
	} else {
		_ = os.Remove(defaultMetaPath)
		fmt.Printf("配置已保留在：%s\n", defaultInstallRoot)
	}

	if len(warnings) > 0 {
		fmt.Println("卸载已完成（含警告）：")
		for _, w := range warnings {
			fmt.Printf("  - %s\n", w)
		}
		return nil
	}

	fmt.Println("YZ-Agent 卸载完成")
	return nil
}
