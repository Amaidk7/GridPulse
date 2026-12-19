package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Millisecond-se-second ke bucket: hamare DB-wale handlers tez hain.
var latencyBuckets = []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5}

// RULE: label mein kabhi station_id, event_id, user_id, session id, URL ya koi aisi cheez nahi
// jo unbounded ho. Wo logs/traces mein jati hai.
var (
	// ---------- OCPP gateway ----------
	OCPPConnectionsActive = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "ocpp_connections_active", Help: "OCPP WebSocket connections currently open."})
	OCPPConnectionsTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "ocpp_connections_total", Help: "OCPP connections accepted since start."})
	OCPPDisconnects = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ocpp_disconnects_total", Help: "OCPP connections that ended, by kind (closed, superseded)."}, []string{"kind"})
	OCPPAuthFailures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "ocpp_auth_failures_total", Help: "Charger connection attempts rejected for bad credentials."})
	OCPPInvalidFrames = promauto.NewCounter(prometheus.CounterOpts{
		Name: "ocpp_invalid_frames_total", Help: "Malformed OCPP frames received."})
	OCPPMessages = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ocpp_messages_total", Help: "OCPP CALLs handled, by action and result."}, []string{"action", "result"})
	OCPPMessageDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "ocpp_message_duration_seconds", Help: "Time to handle one OCPP CALL.", Buckets: latencyBuckets}, []string{"action"})

	// ---------- Commands ----------
	CommandsDispatched = promauto.NewCounter(prometheus.CounterOpts{
		Name: "commands_dispatched_total", Help: "Commands sent to stations."})
	CommandsFinished = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "commands_finished_total", Help: "Commands that reached a final status."}, []string{"status"})
	CommandTimeouts = promauto.NewCounter(prometheus.CounterOpts{
		Name: "command_timeout_total", Help: "Commands that timed out without a station reply."})

	// ---------- Outbox and consumers ----------
	OutboxPending = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "outbox_pending", Help: "Outbox events not yet published to Kafka."})
	OutboxOldestPendingAge = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "outbox_oldest_pending_age_seconds", Help: "Age of the oldest unpublished outbox event."})
	OutboxPublished = promauto.NewCounter(prometheus.CounterOpts{
		Name: "outbox_published_total", Help: "Outbox events published to Kafka."})
	OutboxPublishFailures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "outbox_publish_failures_total", Help: "Outbox events that failed to publish."})

	EventProcessingDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "event_processing_duration_seconds", Help: "Time a consumer spent handling one event.", Buckets: latencyBuckets},
		[]string{"consumer", "event_type"})
	EventsHandled = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "events_handled_total", Help: "Consumer outcomes: ok, retry, dlq."}, []string{"consumer", "outcome"})
	InboxDuplicates = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "inbox_duplicates_total", Help: "Duplicate events skipped by the inbox."}, []string{"consumer"})
	KafkaConsumerLag = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "kafka_consumer_lag", Help: "Records behind the end of the partition, measured by the consumer."},
		[]string{"group", "topic", "partition"})

	// ---------- Alerts, auth, HTTP ----------
	AlertsRaised = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "alerts_raised_total", Help: "New alerts opened, by kind and severity."}, []string{"kind", "severity"})
	AuthLogins = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "auth_login_total", Help: "Login attempts by result: success, failure, blocked."}, []string{"result"})
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total", Help: "API requests by method, route pattern and status."}, []string{"method", "route", "status"})
	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "http_request_duration_seconds", Help: "API request duration by route pattern.", Buckets: latencyBuckets},
		[]string{"method", "route"})

	// ---------- Live gateway ----------
	LiveClients = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "live_clients", Help: "Dashboard streams currently connected."})
	LiveClientsDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "live_clients_dropped_total", Help: "Slow dashboard streams disconnected by the hub."})
	LiveEvents = promauto.NewCounter(prometheus.CounterOpts{
		Name: "live_events_total", Help: "Kafka events fanned out to the live hub."})

	// ---------- Fleet state (monitor process samples these) ----------
	GPStations = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "gp_stations", Help: "Stations by state: online, offline, stale (online but heartbeat older than 90s)."}, []string{"state"})
	GPHeartbeatAgeMax = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "gp_station_heartbeat_age_seconds_max", Help: "Oldest heartbeat among online stations (per-station metrics would explode cardinality)."})
	GPSessionsActive = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "gp_sessions_active", Help: "Charging sessions currently active."})
	GPAlertsOpen = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "gp_alerts_open", Help: "Open alerts by severity."}, []string{"severity"})
	GPPowerAllocatedWatts = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "gp_power_allocated_watts", Help: "Sum of allocated power across all sites."})
	GPPowerAvailableWatts = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "gp_power_available_watts", Help: "Sum of power available to EVs across all sites."})
)

var knownActions = map[string]bool{
	"BootNotification": true, "Heartbeat": true, "StatusNotification": true, "Authorize": true,
	"StartTransaction": true, "MeterValues": true, "StopTransaction": true,
}

// ActionLabel: station jo bhi action bheje, metrics mein sirf jaane-pehchane naam jate hain, baaki "other".
// Warna koi charger rang-birange action bhej ke Prometheus ki series bada sakta hai.
func ActionLabel(action string) string {
	if knownActions[action] {
		return action
	}
	return "other"
}
