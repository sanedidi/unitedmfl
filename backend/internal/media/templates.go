package media

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/lib/pq"
)

// Errors of templates, shown to the admin as they are.
var (
	ErrNoItems      = errors.New("shablonda topshiriq yo‘q")
	ErrTemplateUsed = errors.New("shablonni guruhlar ishlatyapti — avval ularga boshqa shablon bering")
	ErrDefaultTpl   = errors.New("asosiy shablonni o‘chirib bo‘lmaydi — avval boshqasini asosiy qiling")
	ErrNoTemplate   = errors.New("shablon topilmadi")
)

// Template is a set of tasks plans are made from.
type Template struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Note      string   `json:"note"`
	CycleDays int      `json:"cycle_days"`
	IsDefault bool     `json:"is_default"`
	Items     int      `json:"items"`  // number of tasks per team
	Groups    []string `json:"groups"` // codes of the groups whose plan uses it
}

const tplCols = `t.id, t.name, t.note, t.cycle_days, t.is_default,
	(SELECT count(*) FROM media_template_items i WHERE i.template_id = t.id),
	coalesce((SELECT json_agg(g.code ORDER BY g.ord, g.id) FROM media_plans p JOIN team_groups g ON g.id = p.group_id WHERE p.template_id = t.id), '[]')`

func scanTemplate(sc interface{ Scan(...any) error }) (*Template, error) {
	var t Template
	var groups []byte
	if err := sc.Scan(&t.ID, &t.Name, &t.Note, &t.CycleDays, &t.IsDefault, &t.Items, &groups); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(groups, &t.Groups)
	if t.Groups == nil {
		t.Groups = []string{}
	}
	return &t, nil
}

// Templates lists every template, the default one first.
func Templates(ctx context.Context, q Q) ([]*Template, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+tplCols+` FROM media_templates t ORDER BY t.is_default DESC, t.name, t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Template{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTemplate returns a template, or ErrNoTemplate.
func GetTemplate(ctx context.Context, q Q, id int64) (*Template, error) {
	t, err := scanTemplate(q.QueryRowContext(ctx, `SELECT `+tplCols+` FROM media_templates t WHERE t.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoTemplate
	}
	return t, err
}

// DefaultTemplateID is the template new plans get when none is chosen.
func DefaultTemplateID(ctx context.Context, q Q) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM media_templates ORDER BY is_default DESC, id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoTemplate
	}
	return id, err
}

// CreateTemplate makes a template; with copyFrom > 0 it gets that template's
// tasks. The first template ever made is the default one.
func CreateTemplate(ctx context.Context, q Q, name, note string, cycleDays int, copyFrom int64) (int64, error) {
	var id int64
	if err := q.QueryRowContext(ctx, `INSERT INTO media_templates (name, note, cycle_days, is_default)
		VALUES ($1, $2, $3, NOT EXISTS (SELECT 1 FROM media_templates)) RETURNING id`, name, note, cycleDays).Scan(&id); err != nil {
		return 0, err
	}
	if copyFrom > 0 {
		if _, err := q.ExecContext(ctx, `INSERT INTO media_template_items (template_id, ord, title, short, description, stage, with_bloggers, sponsor, rival, offsets, story)
			SELECT $1, ord, title, short, description, stage, with_bloggers, sponsor, rival, offsets, story FROM media_template_items WHERE template_id = $2 ORDER BY ord, id`,
			id, copyFrom); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// SaveTemplateMeta stores the name, note, cycle and the default mark.
func SaveTemplateMeta(ctx context.Context, q Q, t *Template) error {
	if t.IsDefault {
		if _, err := q.ExecContext(ctx, `UPDATE media_templates SET is_default = false WHERE is_default AND id <> $1`, t.ID); err != nil {
			return err
		}
	}
	res, err := q.ExecContext(ctx, `UPDATE media_templates SET name=$2, note=$3, cycle_days=$4,
		is_default = (is_default OR $5), updated_at=now() WHERE id=$1`, t.ID, t.Name, t.Note, t.CycleDays, t.IsDefault)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoTemplate
	}
	return nil
}

// DeleteTemplate removes a template no plan uses; the default one stays.
func DeleteTemplate(ctx context.Context, q Q, id int64) error {
	t, err := GetTemplate(ctx, q, id)
	if err != nil {
		return err
	}
	if len(t.Groups) > 0 {
		return ErrTemplateUsed
	}
	if t.IsDefault {
		return ErrDefaultTpl
	}
	_, err = q.ExecContext(ctx, `DELETE FROM media_templates WHERE id = $1`, id)
	return err
}

// OutOfCycle lists the problems of items against a cycle of cycleDays days:
// every day must be within D−(cycleDays−1) … D. Keys are "items.N.offsets".
func OutOfCycle(items []Item, cycleDays int) map[string]string {
	f := map[string]string{}
	first := -(cycleDays - 1)
	for i, it := range items {
		for _, o := range it.Offsets {
			if o < first || o > 0 {
				f[fmt.Sprintf("items.%d.offsets", i)] = fmt.Sprintf("Kun sikl ichida bo‘lsin: D−%d … D", cycleDays-1)
				break
			}
		}
	}
	return f
}

// pqStrings scans and writes a Postgres text[].
type pqStrings = pq.StringArray

// pqInts scans a Postgres int[].
type pqInts = pq.Int64Array
