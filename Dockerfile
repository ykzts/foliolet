FROM scratch

ARG TARGETARCH
COPY --chmod=0555 linux_${TARGETARCH}/foliolet /usr/local/bin/foliolet
COPY --chmod=0444 linux_${TARGETARCH}/LICENSE linux_${TARGETARCH}/THIRD_PARTY_NOTICES.txt /usr/share/doc/foliolet/

USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=5s --start-period=30s --start-interval=1s \
  CMD ["/usr/local/bin/foliolet", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/foliolet"]
CMD ["serve", "--seed", "/seed", "--addr", "0.0.0.0:8080"]
