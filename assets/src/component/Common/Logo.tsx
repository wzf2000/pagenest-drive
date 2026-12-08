import { Box, Skeleton, useTheme } from "@mui/material";
import React, { useEffect, useRef } from "react";
import { useAppSelector } from "../../redux/hooks.ts";
import { brandName } from "../../brand.ts";

const Logo = (props: any) => {
  const theme = useTheme();
  const imageRef = useRef<HTMLImageElement>();
  const [loaded, setLoaded] = React.useState(false);
  const { mode } = theme.palette;
  const logo = useAppSelector((state) => state.siteConfig.basic.config.logo);
  const logo_light = useAppSelector((state) => state.siteConfig.basic.config.logo_light);
  const name = useAppSelector((state) => state.siteConfig.basic.config.title) || brandName;
  useEffect(() => {
    setLoaded(logo == logo_light);
  }, [mode]);

  useEffect(() => {
    if (imageRef.current?.complete) {
      setLoaded(true);
    }
  }, []);

  return (
    <>
      {(!logo || !loaded) && <Skeleton animation="wave" {...props} />}
      {logo && (
        <Box
          ref={imageRef}
          component={"img"}
          onLoad={() => setLoaded(true)}
          src={mode === "light" ? logo : logo_light}
          alt={name}
          {...props}
          sx={{
            display: loaded ? "block" : "none",
            // disable drag
            userSelect: "none",
            WebkitUserDrag: "none",
            MozUserDrag: "none",
            msUserDrag: "none",
            ...props.sx,
          }}
        />
      )}
    </>
  );
};

export default Logo;
