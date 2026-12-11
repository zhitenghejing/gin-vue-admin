// identity binds an existing administrative business record to an explicitly selected
// Keycloak subject. It does not match accounts by username, email, or phone.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/service"
	"go.uber.org/zap"
)

func main() {
	cfg := flag.String("config", "config.yaml", "configuration file")
	userID := flag.Uint("user-id", 0, "existing platform administrative user ID")
	subject := flag.String("subject", "", "explicit Keycloak user ID")
	migrate := flag.Bool("migrate", false, "create identity tables without changing business tables")
	provision := flag.Bool("provision", false, "create a Keycloak account for the explicitly selected local user; set initial credentials in Keycloak")
	previousIssuer := flag.String("previous-issuer", "", "rebind the same realm after an explicit hostname change; revoke old sessions")
	initRole := flag.Bool("init-login-role", false, "install the minimal welcome/self-profile role configured for first-login provisioning")
	cleanup := flag.Bool("cleanup", false, "remove expired identity transactions, grants and sessions")
	admit := flag.Bool("console-admit", false, "允许已完成显式绑定的公司账号登录致慧控制台")
	deny := flag.Bool("console-deny", false, "仅撤销致慧控制台准入")
	render := flag.Bool("company-render-config", false, "render the private company installation config from environment")
	company := flag.Bool("company-bootstrap", false, "bootstrap a dedicated company PostgreSQL deployment and admit the explicit administrator")
	defaultConfig := flag.String("company-default-config", "/app/config.docker.yaml", "供 company-render-config 读取的致慧配置模板")
	flag.Parse()
	if *render {
		if err := renderCompanyConfig(*cfg, *defaultConfig); err != nil {
			fmt.Fprintln(os.Stderr, "生成公司中控配置失败:", err)
			os.Exit(1)
		}
		fmt.Println("公司中控私有配置已就绪")
		return
	}
	if (*admit && *deny) || (*company && (*userID == 0 || *subject == "")) || !*company && !*migrate && !*initRole && !*cleanup && *previousIssuer == "" && (*userID == 0 || !*provision && !*admit && !*deny && *subject == "") {
		fmt.Fprintln(os.Stderr, "使用 --migrate、--cleanup，或 --user-id 配合 --subject/--provision")
		os.Exit(2)
	}
	conf, err := readConfig(*cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法读取配置或配置无效")
		os.Exit(1)
	}
	global.GVA_CONFIG = conf
	global.GVA_LOG = zap.NewNop()
	global.GVA_DB = initialize.Gorm()
	runtime, err := service.ServiceGroupApp.SystemServiceGroup.IdentityService.Runtime()
	if err == nil {
		timeout := 30 * time.Second
		if *company {
			timeout = 3 * time.Minute
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if *company {
			err = runtime.BootstrapCompanyConsole(ctx, *userID, *subject)
		} else if *migrate {
			err = runtime.Migrate(ctx)
		} else if *initRole {
			err = runtime.InitLoginRole(ctx)
		} else if *previousIssuer != "" {
			err = runtime.RebindIssuer(ctx, *previousIssuer)
		} else if *cleanup {
			err = runtime.Cleanup(ctx)
		} else if *admit || *deny {
			err = runtime.SetCompanyConsoleAdmission(ctx, *userID, *admit)
		} else if *provision {
			err = runtime.ProvisionAdmin(ctx, *userID)
		} else {
			err = runtime.BindAdmin(ctx, *userID, *subject)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "身份操作失败:", err)
		os.Exit(1)
	}
	fmt.Println("身份操作完成")
}
