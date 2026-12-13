#!/bin/sh
set -eu
git config core.hooksPath .githooks
code=$(curl -s -o /dev/null -w '%{http_code}' --aws-sigv4 aws:amz:us-east-1:s3 --user "$API_S3_ACCESS_KEY_ID:$API_S3_SECRET_ACCESS_KEY" -X PUT "$API_S3_ENDPOINT/$API_S3_BUCKET")
case $code in
200 | 409) ;;
*)
	echo "create bucket $API_S3_BUCKET: HTTP $code" >&2
	exit 1
	;;
esac
