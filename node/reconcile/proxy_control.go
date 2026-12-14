package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const proxyCallSlack = 60 * time.Second

// The proxy gives up this much sooner, so it never switches to a container we're about to discard.
const proxyWaitMargin = 15 * time.Second

// Deploy asks the proxy to switch; it ends with shutdown. A deploy the proxy didn't confirm may
// still have switched: ask Target.
func (p proxyHandle) Deploy(shutdown context.Context, request proxySwitch) error {
	bound := request.HealthTimeout + proto.DrainTimeout + proxyCallSlack
	wait := bound - (proto.DrainTimeout + proxyWaitMargin)
	deploy := proto.DeployRequest{
		Target:          request.Target,
		Hosts:           request.Hosts,
		HealthPath:      request.HealthPath,
		HealthTimeoutMs: request.HealthTimeout.Milliseconds(),
		WaitMs:          wait.Milliseconds(),
	}
	call, cancel := context.WithTimeout(shutdown, bound)
	defer cancel()
	err := proto.ProxyDeploy(call, request.Service, deploy)
	if err == nil {
		return nil
	}
	if shutdown.Err() != nil {
		return fmt.Errorf("%s deploy %s: interrupted", proto.ProxyName, request.Service)
	}
	if errors.Is(call.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s deploy %s: no answer within %s", proto.ProxyName, request.Service, bound)
	}
	return fmt.Errorf("%s deploy %s: %w", proto.ProxyName, request.Service, err)
}

// Target is where the proxy sends a service now; "" when nowhere. Not cancellable: it runs after a
// deploy was interrupted.
func (p proxyHandle) Target(service string) (string, error) {
	services, err := p.list()
	if err != nil {
		return "", err
	}
	for _, one := range services {
		if one.Name == service {
			return one.Target, nil
		}
	}
	return "", nil
}

func (p proxyHandle) Remove(service string) error {
	err := p.control("remove", proxyControlTimeout+proto.DrainTimeout, func(ctx context.Context) error {
		return proto.ProxyRemove(ctx, service)
	})
	var refused *proto.ControlServerError
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// Unroute removes every service the proxy sends to one of these containers.
func (p proxyHandle) Unroute(ids []string) error {
	hosts := map[string]struct{}{}
	for _, id := range ids {
		hosts[docker.Short(id)] = struct{}{}
	}
	services, err := p.list()
	if err != nil {
		return err
	}
	for _, service := range services {
		host := service.Target
		if cut := strings.LastIndex(host, ":"); cut >= 0 {
			host = host[:cut]
		}
		if _, ok := hosts[host]; ok {
			if err := p.Remove(service.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p proxyHandle) SetPeering(peering proto.Peering) error {
	return p.control("peering", proxyControlTimeout, func(ctx context.Context) error {
		return proto.ProxySetPeering(ctx, peering)
	})
}

func (p proxyHandle) list() ([]proto.Service, error) {
	var services []proto.Service
	err := p.control("list", proxyControlTimeout, func(ctx context.Context) error {
		listed, err := proto.ProxyList(ctx)
		services = listed
		return err
	})
	return services, err
}

// control makes one call to the control socket, waiting at most after for its answer.
func (p proxyHandle) control(call string, after time.Duration, answer func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), after)
	defer cancel()
	err := answer(ctx)
	if err == nil {
		return nil
	}
	return controlError(call, ctx, after, err)
}

// controlError is a failed control call: no answer within after, or the call's own error.
func controlError(call string, ctx context.Context, after time.Duration, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s %s: no answer within %s", proto.ProxyName, call, after)
	}
	return fmt.Errorf("%s %s: %w", proto.ProxyName, call, err)
}

func (p proxyHandle) Certificates() ([]proto.CertRef, error) {
	var held []proto.CertRef
	err := p.control("certificates", proxyControlTimeout, func(ctx context.Context) error {
		listed, err := proto.ProxyCertificates(ctx)
		held = listed
		return err
	})
	return held, err
}

func (p proxyHandle) PutCertificate(certificate proto.Certificate) error {
	return p.control("certificate", proxyControlTimeout, func(ctx context.Context) error {
		return proto.ProxyPutCertificate(ctx, certificate)
	})
}

func (p proxyHandle) DropCertificate(name string) error {
	return p.control("certificate", proxyControlTimeout, func(ctx context.Context) error {
		return proto.ProxyDropCertificate(ctx, name)
	})
}
