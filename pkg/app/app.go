package app

import (
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/homeassistant"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/scanner"
)

type Application struct {
	config   *config.Config
	logger   *logrus.Logger
	version  string
	services *ServiceManager
	handlers *EventHandlers
}

func NewApplication(cfg *config.Config, logger *logrus.Logger, version string) *Application {
	app := &Application{
		config:  cfg,
		logger:  logger,
		version: version,
	}

	app.services = NewServiceManager(logger)
	app.handlers = NewEventHandlers(logger)

	return app
}

func (app *Application) Initialize() error {
	app.logger.Info("Initializing application components...")

	key, err := app.config.ESPHome.Key()
	if err != nil {
		return err
	}
	server := esphome.NewServer(&esphome.Config{
		Port:         app.config.ESPHome.Port,
		Key:          key,
		Name:         esphome.NodeName(app.config.HomeAssistant.InstanceID),
		FriendlyName: "Barcode Bridge " + app.config.HomeAssistant.InstanceID,
		Version:      app.version,
		MDNS:         *app.config.ESPHome.MDNS,
	}, app.logger)

	haManager := homeassistant.NewIntegration(server, app.logger)

	scannerManager := scanner.NewScannerManagerFromMap(app.config.Scanners, app.logger)
	scannerManager.SetReconnectDelay(5 * time.Second)

	feedbackTimeouts := make(map[string]time.Duration)
	for _, scannerConfig := range app.config.Scanners {
		if scannerConfig.FeedbackTimeout > 0 {
			feedbackTimeouts[scannerConfig.ID] = scannerConfig.FeedbackTimeout
		}
		scannerName := scannerConfig.Name
		if scannerName == "" {
			scannerName = scannerConfig.ID
		}
		haManager.AddScanner(scannerConfig.ID, scannerName, &scannerConfig)
	}

	app.services.Register("esphome", server)
	app.services.Register("scanner", scannerManager)

	app.handlers.SetupHandlers(haManager, scannerManager, feedbackTimeouts)

	return nil
}

func (app *Application) Start() error {
	return app.services.StartAll()
}

func (app *Application) Stop() error {
	return app.services.StopAll()
}
