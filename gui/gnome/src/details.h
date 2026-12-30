/* Albums, songs and artists in detail: what stands above a list of songs, the page
 * of a song, the releases of an artist, and the way from a song to its album. */
#pragma once
#include <adwaita.h>

/* What these need from the window. */
typedef struct {
  void          (*open_album)(const char *id, const char *name);
  void          (*open_artist)(const char *id);
  void          (*toast)(const char *msg);
  GtkWidget    *(*picture)(int size);
  void          (*fetch_picture)(GtkPicture *pic, const char *url);
  GtkWidget    *(*section_title)(const char *text);
  GtkWidget    *(*new_album)(const char *name); /* a page that still waits for its album */
  void          (*fill_album)(GtkWidget *page, const char *id); /* "": there is none */
  void          (*present)(AdwDialog *dialog, GtkWidget *parent);
} DetailsHost;
void details_init(const DetailsHost *window);

/* The cover, the name, Play and Shuffle above a list of songs. */
typedef struct {
  GtkWidget  *cover; /* holds the picture, if the list has one */
  GtkLabel   *title, *line, *facts;
  GtkBox     *buttons; /* Play, Shuffle and what the window adds */
  gboolean    album;
  guint       req; /* drops the answer to an earlier request */
} ListHeader;
/* rows is the scrolled list; the header hides where the window is too low for it. */
GtkWidget *list_with_header_new(ListHeader *h, GtkWidget *rows, GCallback play,
                                GCallback shuffle, gpointer data);
/* Another list is loading. owner keeps the header alive meanwhile. */
void list_header_playlist(ListHeader *h, const char *id); /* or any list, NULL */
void list_header_album(ListHeader *h, GtkWidget *owner, const char *id);
void list_header_tracks(ListHeader *h, guint n, const char *first_cover);
/* Where a playlist is listed, its cover is known; its songs do not tell it. */
void playlist_cover_remember(const char *id, const char *url);

void song_go_to_album(const char *id, const char *album);
void song_details_show(GtkWidget *parent, const char *id, const char *name);

/* Fills box, which shows the profile's albums, with every release by type. Without
 * an answer it stays as it is. */
void releases_load(GtkWidget *box, const char *artist_id);
