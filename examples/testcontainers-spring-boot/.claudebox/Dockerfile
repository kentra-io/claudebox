FROM claudebox-agent:latest

USER root
RUN apt-get update \
  && apt-get install -y --no-install-recommends openjdk-21-jdk-headless \
  && rm -rf /var/lib/apt/lists/* \
  && ln -s /usr/lib/jvm/java-21-openjdk-* /usr/lib/jvm/java-21
USER agent

ENV JAVA_HOME=/usr/lib/jvm/java-21
