import React, { Fragment } from "react";
import { NoSsr } from '@sistent/sistent'
import { FavoriteIcon, Typography, Paper, styled, accentGrey } from "@sistent/sistent";
const Item = styled(Paper)(({ theme }) => ({
  backgroundColor: accentGrey[20],
  padding: theme.spacing(2),
  color: theme.palette.background.secondary,
  minWidth: "100%",
  border: "0",
}));

const CommunityLink = styled("a")(({ theme }) => ({
  cursor: "pointer",
  display: "inline",
  verticalAlign: "middle",
  color: theme.palette.text.disabled,
  textDecoration: "none",
  "&:focus-visible": {
    outline: "2px solid currentColor",
    outlineOffset: "2px",
    borderRadius: "2px",
  },
}));

const StyledFavoriteIcon = styled(FavoriteIcon)(({ theme }) => ({
  display: "inline",
  verticalAlign: "top",
  fill: theme.palette.icon.brand
}));

export default function Footer() {
  return (
    <Fragment>
      <NoSsr>
        <Item component="footer" square variant="outlined">
          <Typography
            variant="body2"
            align="center"
            color="textSecondary"
            component="p"
          >
            <CommunityLink
              href="https://meshery.io"
              target="_blank"
              rel="noopener noreferrer"
            >
              Built with <StyledFavoriteIcon sx={{ color: "blue" }} /> by the Meshery Community
            </CommunityLink>
          </Typography>
        </Item>
      </NoSsr>
    </Fragment>
  );
}
