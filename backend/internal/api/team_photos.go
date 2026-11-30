package api

import (
	"archive/zip"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// Team page → «Rasmlar va ro‘yxat»: one zip with every active player's photo
// named after the player, the AI kit photos approved for them in a folder of
// their own, and a text list of the names.

type photoRow struct {
	name, pos  string
	number     sql.NullInt64
	media      bool
	photo, kit string
}

var photoText = map[string]map[string]string{
	"uz": {
		"photos": "Rasmlar", "kit": "Formada", "list": "Ro'yxat.txt",
		"team": "Jamoa", "players": "O‘YINCHILAR", "media": "MEDIA SHAXSLAR",
		"nophoto": "Rasmi yo‘q", "kitnote": "«Formada» papkasida — AI forma kiygizgan va tasdiqlangan rasmlar.",
		"GK": "Darvozabon", "DF": "Himoyachi", "MF": "Yarim himoyachi", "FW": "Hujumchi",
	},
	"ru": {
		"photos": "Фото", "kit": "В форме", "list": "Список.txt",
		"team": "Команда", "players": "ИГРОКИ", "media": "МЕДИА-ЛИЦА",
		"nophoto": "Нет фото", "kitnote": "В папке «В форме» — одобренные фото, где AI одел игрока в форму команды.",
		"GK": "Вратарь", "DF": "Защитник", "MF": "Полузащитник", "FW": "Нападающий",
	},
}

var badFileChars = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]+`)

func (s *Server) teamPhotos(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	ctx := r.Context()
	var team, short string
	err = s.DB.QueryRowContext(ctx, `SELECT name, short_name FROM teams WHERE id = $1`, id).Scan(&team, &short)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT full_name, number, position, is_media, photo_url, kit_approved_url
		FROM players WHERE team_id = $1 AND is_active
		ORDER BY is_media, jersey_ord(number) NULLS LAST, number NULLS LAST, full_name`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var list []photoRow
	for rows.Next() {
		var p photoRow
		if err := rows.Scan(&p.name, &p.number, &p.pos, &p.media, &p.photo, &p.kit); err != nil {
			rows.Close()
			httpx.Fail(w, r, err)
			return
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if len(list) == 0 {
		httpx.Fail(w, r, httpx.BadRequest("Jamoada faol o‘yinchi yo‘q"))
		return
	}

	t := photoText[httpx.Lang(r)]
	zipName := "Rasmlar-" + asciiName(short, id) + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+zipName+`"`)
	w.Header().Set("Cache-Control", "no-store")
	zw := zip.NewWriter(w)
	defer zw.Close()

	used := map[string]bool{}
	put := func(dir, base, src string) bool {
		if i := strings.IndexAny(src, "?#"); i > 0 && strings.Contains(src, "/uploads/") {
			src = src[:i] // a cache-busting ?v= is not a part of the file name on disk
		}
		data, err := s.readAsset(ctx, aiAsset{URL: src})
		if err != nil || len(data) == 0 {
			return false
		}
		ext := strings.ToLower(path.Ext(urlPath(src)))
		if ext == "" || len(ext) > 5 {
			ext = ".jpg"
		}
		name := dir + "/" + base + ext
		for i := 2; used[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s/%s (%d)%s", dir, base, i, ext)
		}
		used[strings.ToLower(name)] = true
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store}) // images are compressed already
		if err != nil {
			return false
		}
		_, err = f.Write(data)
		return err == nil
	}

	var players, media, missing []string
	hasKit := false
	for _, p := range list {
		base := strings.TrimSpace(badFileChars.ReplaceAllString(p.name, " "))
		label := p.name
		switch {
		case p.media:
			base = "Media - " + base
		case p.number.Valid:
			base = fmt.Sprintf("%d - %s", p.number.Int64, base)
			label = fmt.Sprintf("№%d  %s", p.number.Int64, p.name)
		}
		if !p.media && t[p.pos] != "" {
			label += " — " + t[p.pos]
		}
		ok := p.photo != "" && put(t["photos"], base, p.photo)
		if p.kit != "" && put(t["kit"], base, p.kit) {
			hasKit = true
		}
		if !ok {
			missing = append(missing, p.name)
		}
		if p.media {
			media = append(media, label)
		} else {
			players = append(players, label)
		}
	}

	var b strings.Builder
	b.WriteString("\ufeff") // BOM: Windows Notepad shows the Uzbek letters right
	line := func(s string) { b.WriteString(s + "\r\n") }
	line(t["team"] + ": " + team)
	section := func(title string, names []string) {
		if len(names) == 0 {
			return
		}
		line("")
		line(fmt.Sprintf("%s (%d)", title, len(names)))
		for i, n := range names {
			line(fmt.Sprintf("%d. %s", i+1, n))
		}
	}
	section(t["players"], players)
	section(t["media"], media)
	if len(missing) > 0 {
		line("")
		line(t["nophoto"] + ": " + strings.Join(missing, ", "))
	}
	if hasKit {
		line("")
		line(t["kitnote"])
	}
	if f, err := zw.Create(t["list"]); err == nil {
		_, _ = f.Write([]byte(b.String()))
	}
}

// urlPath is the path part of an upload URL (no query), for its extension.
func urlPath(src string) string {
	if u, err := url.Parse(src); err == nil {
		return u.Path
	}
	return src
}

// asciiName keeps the header filename plain ASCII; the admin names the file itself.
func asciiName(short string, id int64) string {
	out := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, short)
	if out == "" {
		return fmt.Sprint(id)
	}
	return out
}
