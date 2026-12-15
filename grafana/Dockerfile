# Grafana for the hybrid model gateway (issue #7): grafana-oss with the
# Athena and X-Ray data sources baked in, so the running task downloads
# nothing, and with its data sources and dashboards provisioned from files
# in this directory (ADR-0014). Built for arm64 by scripts/push-grafana.
FROM grafana/grafana-oss:13.0.2

# Plugins live outside /var/lib/grafana, where the EFS volume holding
# Grafana's own state is mounted and would hide them.
ENV GF_PATHS_PLUGINS=/opt/grafana-plugins
USER root
RUN mkdir -p /opt/grafana-plugins \
 && grafana cli --pluginsDir /opt/grafana-plugins plugins install grafana-athena-datasource 3.4.3 \
 && grafana cli --pluginsDir /opt/grafana-plugins plugins install grafana-x-ray-datasource 2.17.9 \
 && chown -R 472:0 /opt/grafana-plugins
COPY provisioning/ /etc/grafana/provisioning/
COPY dashboards/ /var/lib/grafana-dashboards/
USER 472
