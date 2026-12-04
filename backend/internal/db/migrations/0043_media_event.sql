-- A goal marked as scored by a media person (the Live-pult «Media gol» button,
-- or a player with players.is_media). The board says so on the goal screen.
ALTER TABLE match_events ADD COLUMN IF NOT EXISTS media BOOLEAN NOT NULL DEFAULT false;
