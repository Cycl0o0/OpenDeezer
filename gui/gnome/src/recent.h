/* The searches the listener made before, under the empty search field. */
#pragma once
#include <adwaita.h>

/* What the list needs from the window. */
typedef struct {
  void       (*search)(const char *text); /* a row was chosen */
  void       (*cleared)(void);
  GtkWidget *(*section_title)(const char *text);
} RecentHost;

/* Adds those of the listener with this DZListenerKey to box, the last one first, with
 * a row that clears them. Nothing to list: nothing is added. */
void recent_searches_fill(GtkWidget *box, const RecentHost *host, const char *listener);
