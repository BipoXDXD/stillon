# O Postgres de produção da VPS: a imagem OFICIAL, a mesma (tag e digest) do
# deploy/vps/compose.prod.yaml. Este arquivo não se constrói: é o ponto fixo
# do digest para o Dependabot (ecossistema docker) e para quem precisa da
# imagem num script (sed -n 's/^FROM //p'). O MESMO digest está no
# compose.prod.yaml, no compose.yaml, na perna 18 do .github/workflows/ci.yml e
# no internal/storage/testdb; o TestPostgres18DigestIsTheSameEverywhere fica
# vermelho até todos andarem juntos.
FROM postgres:18-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71
