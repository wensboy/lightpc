package serviceGreetImpl

import (
	"log/slog"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineLog "github.com/wensboy/lightpc/backend/domain/engine/log"
	domainService "github.com/wensboy/lightpc/backend/domain/service"
	"github.com/wensboy/lightpc/backend/internal/cast"
)

// GreetService is a sample service: it holds the smallest field set a service needs and shows the lifecycle shape.
type GreetService struct {
	direct  engineLog.DirectClient
	fanout  engineLog.FanoutClient
	pattern engineLog.PatternClient
}

func NewGreetService() *GreetService {
	return &GreetService{}
}

func (s *GreetService) Group() string {
	return domainService.GroupGreet
}

// Init resolves the log engines from the service context so Greet can exercise every sink.
func (s *GreetService) Init(sCtx domainService.ServiceContext) error {
	if engine, ok := sCtx.Engines[domainEngine.GroupLog+"."+domainEngine.NameDirect]; ok {
		s.direct, _ = cast.As[engineLog.DirectClient](engine)
	}
	if engine, ok := sCtx.Engines[domainEngine.GroupLog+"."+domainEngine.NameFanout]; ok {
		s.fanout, _ = cast.As[engineLog.FanoutClient](engine)
	}
	if engine, ok := sCtx.Engines[domainEngine.GroupLog+"."+domainEngine.NamePattern]; ok {
		s.pattern, _ = cast.As[engineLog.PatternClient](engine)
	}
	return nil
}

func (s *GreetService) Deinit() error {
	return nil
}

// Greet writes one record through every log route before answering.
//
// Per invocation the expected outcome is: one console record, two records in debug.log (slog default
// and the named direct logger), one record each in process.log and error.log, two records in
// network_debug_up.log and one in network_warn_up.engineLog.
func (s *GreetService) Greet(name string) string {
	// Direct: the slog default resolves to the first console handler of the direct group.
	slog.Info("greet via slog default", "name", name)

	if s.direct != nil {
		if logger, ok := s.direct.Logger("dev.file"); ok {
			logger.Info("greet via direct", "name", name)
		}
	}

	if s.fanout != nil {
		if logger, ok := s.fanout.Logger("dev.test"); ok {
			logger.Info("greet via fanout", "name", name)
		}
	}

	if s.pattern != nil {
		// One route only, so the output stays readable.
		if logger, ok := s.pattern.Logger("network.debug"); ok {
			logger.Info("greet via pattern debug", "name", name)
		}
		if logger, ok := s.pattern.Logger("network.*"); ok {
			logger.Info("greet via pattern", "name", name)
		}
	}

	return "hello " + name
}
