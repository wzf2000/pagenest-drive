#!/bin/sh
set -e
supervisord -c ./aria2.supervisor.conf
exec ./pagenest-drive
