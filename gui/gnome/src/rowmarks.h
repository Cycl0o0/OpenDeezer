/* The marks a song carries wherever it is listed: a play glyph on the one in the
 * player, a heart on the liked ones. */
#pragma once
#include <gtk/gtk.h>

typedef enum { ROW_MARK_PLAYING, ROW_MARK_LIKED } RowMark;

/* A mark, hidden until its song is playing or liked. title is the row, or the
 * label, that stands out while the song plays; NULL for a heart. */
GtkWidget *row_mark_new(RowMark kind, const char *hint, GtkWidget *title);
void       row_mark_set(GtkWidget *mark, const char *id); /* the song it is about */

/* What they show. liked is a set of ids and stays the caller's. */
void row_marks_set_playing(const char *id);
void row_marks_set_liked(GHashTable *liked);
