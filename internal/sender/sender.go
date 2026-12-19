package sender

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/nikanjam/LOG-DETECTIVE/internal/buffer"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
	"github.com/nikanjam/LOG-DETECTIVE/internal/version"
)

type Options struct {
	Endpoint           string
	BatchSize          int
	BatchMaxBytes      int
	Timeout            time.Duration
	RetryMaxInterval   time.Duration
	CAFile             string
	CertFile           string
	KeyFile            string
	InsecureSkipVerify bool
	AgentID            string
}

type Sender struct {
	opts   Options
	buf    *buffer.Buffer
	store  *state.Store
	client *http.Client
}

func New(buf *buffer.Buffer, store *state.Store, opts Options) (*Sender, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: opts.InsecureSkipVerify}
	if opts.CAFile != "" {
		pem, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no CA certificates in %s", opts.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	if opts.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(opts.CertFile, opts.KeyFile)
		if err != nil {
			return nil, err
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	return &Sender{
		opts:  opts,
		buf:   buf,
		store: store,
		client: &http.Client{
			Timeout:   opts.Timeout,
			Transport: &http.Transport{TLSClientConfig: tlsCfg},
		},
	}, nil
}

func (s *Sender) SendOnce(ctx context.Context) (int, error) {
	batch, err := s.nextBatch()
	if err != nil || batch == nil {
		return 0, err
	}
	if err := s.store.SaveBatch(state.Batch{ID: batch.BatchID, FirstSeq: batch.Events[0].Sequence, LastSeq: batch.Events[len(batch.Events)-1].Sequence, Status: "inflight"}); err != nil {
		return 0, err
	}
	if err := s.post(ctx, *batch); err != nil {
		return 0, err
	}
	last := batch.Events[len(batch.Events)-1].Sequence
	if err := s.buf.MarkDelivered(last); err != nil {
		return 0, err
	}
	if err := s.store.SaveBatch(state.Batch{ID: batch.BatchID, FirstSeq: batch.Events[0].Sequence, LastSeq: last, Status: "delivered"}); err != nil {
		return 0, err
	}
	return len(batch.Events), nil
}

func (s *Sender) nextBatch() (*protocol.Batch, error) {
	if inflight, ok, err := s.store.InflightBatch(); err != nil {
		return nil, err
	} else if ok {
		events, err := s.buf.ReadRange(inflight.FirstSeq, inflight.LastSeq)
		if err != nil {
			return nil, err
		}
		if len(events) == 0 {
			return nil, nil
		}
		return &protocol.Batch{
			BatchID: inflight.ID, ProtocolVersion: version.Protocol, AgentVersion: version.Agent,
			SchemaVersion: version.Schema, AgentID: s.opts.AgentID, CreatedAt: time.Now().UTC(), Events: events,
		}, nil
	}
	delivered, err := s.store.DeliveredThrough()
	if err != nil {
		return nil, err
	}
	durable := s.buf.DurableSeq()
	if durable <= delivered {
		return nil, nil
	}
	to := delivered + uint64(s.opts.BatchSize)
	if to > durable {
		to = durable
	}
	events, err := s.buf.ReadRange(delivered+1, to)
	if err != nil || len(events) == 0 {
		return nil, err
	}
	return &protocol.Batch{
		BatchID: uuid.NewString(), ProtocolVersion: version.Protocol, AgentVersion: version.Agent,
		SchemaVersion: version.Schema, AgentID: s.opts.AgentID, CreatedAt: time.Now().UTC(), Events: events,
	}, nil
}

func (s *Sender) post(ctx context.Context, batch protocol.Batch) error {
	body, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.opts.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LogDetective-Protocol", version.Protocol)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return fmt.Errorf("retryable status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("permanent status %d: %s", resp.StatusCode, string(raw))
	}
	var ack protocol.Ack
	if err := json.Unmarshal(raw, &ack); err != nil {
		return fmt.Errorf("invalid ack: %w", err)
	}
	if ack.BatchID != batch.BatchID || ack.Status != "accepted" {
		return fmt.Errorf("ack mismatch for batch %s", batch.BatchID)
	}
	return nil
}

func Backoff(attempt int, max time.Duration) time.Duration {
	d := time.Second << attempt
	if d > max || d <= 0 {
		d = max
	}
	jitter := time.Duration(rand.Int63n(int64(d/2 + 1)))
	return d/2 + jitter
}
